package client

import (
	"context"
	"crypto/md5" // #nosec G501 -- names a test file
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/access"
	"maillens/internal/config"
	"maillens/internal/engine"
	"maillens/internal/ingest"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/source/fake"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// The client against the page side of the interface, on the scratch PostgreSQL of MAILLENS_TEST_PG: the page's own index
// (maillens_cl_home), the register, and the index the page makes for the client (mlcit_jane01), all dropped before and
// after. Jane (JANE01) may sync a mailbox; Bob (BOB01) has an account but may not.

const (
	testPrefix = "mlcit_"
	janeSchema = testPrefix + "jane01"
	janeBox    = "mailbox:Jane Doe"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.t.IsZero() {
		return time.Now()
	}
	return c.t
}

func (c *clock) jump(d time.Duration) {
	c.mu.Lock()
	c.t = time.Now().Add(d)
	c.mu.Unlock()
}

type pageEnv struct {
	t        *testing.T
	home     *pg.DB
	multi    *pg.Multi
	conn     *pgx.Conn
	srv      *httptest.Server
	ing      *ingest.Server
	cfg      ingest.Config
	clock    *clock
	attDir   string
	program  string
	sessions map[string]access.Principal // X-Test-Session -> person, the stand-in of the sign-in of the page
	ssoDone  bool                        // the stand-in of the Windows sign-in says ok
	hellos   atomic.Int64                // how often a client asked what the page offers
}

var people = map[string]access.Principal{
	"JANE01":  {EE: "JANE01", Name: "Jane Doe", Email: "jane@example.com"},
	"BOB01":   {EE: "BOB01", Name: "Bob Builder", Email: "bob@example.com"},
	"KIM01":   {EE: "KIM01", Name: "Kim Keeper", Email: "kim@example.com"},
	"NOMAIL1": {EE: "NOMAIL1", Name: "Nora NoMail", Email: "-"},
}

func newPageEnv(t *testing.T) *pageEnv {
	t.Helper()
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set: the PostgreSQL tests are skipped")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() {
		for _, s := range []string{"maillens_cl_home", janeSchema, testPrefix + "kim01", testPrefix + "nomail1", pg.RegistrySchema} {
			_, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+s+` CASCADE`)
		}
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	drop()
	t.Cleanup(drop)
	home, err := pg.OpenDSN(ctx, dsn, "maillens_cl_home", 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(home.Close)
	if err := home.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	box, err := home.Register(ctx, pg.Registration{Name: "Common", OwnerEmail: "pqe@example.com", Mode: model.MailboxShared})
	if err != nil {
		t.Fatal(err)
	}
	e := &pageEnv{t: t, home: home, conn: conn, clock: &clock{}, attDir: t.TempDir(), sessions: map[string]access.Principal{}}
	e.multi = pg.NewMulti(home, box.Number)
	e.program = filepath.Join(t.TempDir(), "maillens.exe")
	if err := os.WriteFile(e.program, []byte("the program of the page"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl := config.Default()
	cl.Clients = config.Clients{Enabled: true, Allowed: []string{"jane01", "KIM01", "NOMAIL1"}, AttachmentsDir: e.attDir, MaxUploadMB: 1, TokenDays: 90, SchemaPrefix: testPrefix}
	cl.Attachments.MinFreeMB = 0
	e.cfg = ingest.Config{
		BasePath: "/maillens", Home: home, Register: e.multi, Clients: cl.Clients, Sync: cl.Sync, Attach: cl.Attachments,
		Resolve: func(_ context.Context, ee string) (access.Principal, error) {
			if p, ok := people[strings.ToUpper(ee)]; ok {
				return p, nil
			}
			return access.Principal{}, access.ErrNoAccount
		},
		Session: func(_ http.ResponseWriter, r *http.Request) (access.Principal, bool) {
			who := r.Header.Get("X-Test-Session")
			if c, err := r.Cookie("test_session"); err == nil && who == "" {
				who = c.Value
			}
			p, ok := people[who]
			return p, ok
		},
		Password: true, Version: "9.9.9", Program: func() (string, error) { return e.program, nil },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: e.clock.now,
	}
	e.start()
	return e
}

func (e *pageEnv) start() {
	e.ing = ingest.New(e.cfg)
	mux := http.NewServeMux()
	page := e.ing.Handler()
	mux.HandleFunc("/maillens"+ingest.Path, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/hello") {
			e.hellos.Add(1)
		}
		page.ServeHTTP(w, r)
	})
	e.mountAuth(mux)
	e.srv = httptest.NewServer(mux)
	e.t.Cleanup(e.srv.Close)
	e.t.Cleanup(e.ing.Close)
}

// client is a Remote of Jane with a token.
func (e *pageEnv) client(ee string) *Remote {
	e.t.Helper()
	token, err := e.home.IssueClientToken(context.Background(), ee, "PC-1", "0.3.2")
	if err != nil {
		e.t.Fatal(err)
	}
	r := NewRemote(e.srv.URL+"/maillens", "PC-1", "0.3.2", "en")
	r.SetToken(token)
	return r
}

func (e *pageEnv) clientIndex() *pg.DB {
	d, err := e.home.WithSchema(janeSchema)
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

// ---- a mailbox in the fake Outlook ----

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func mailItem(entry, subject string, n int, rcpts ...string) fake.Item {
	it := fake.Item{
		Meta: model.Meta{EntryID: entry, FolderPath: `Jane Doe\Inbox`, InternetMessageID: "<" + entry + "@example.com>", Subject: subject,
			SenderName: "Carl", SenderEmail: "carl@example.com", ReceivedAt: t0.Add(time.Duration(n) * time.Hour), ModifiedAt: t0.Add(time.Duration(n) * time.Hour), SizeBytes: 100},
		Body: "invented text of " + entry,
	}
	for _, a := range rcpts {
		it.Recipients = append(it.Recipients, model.Recipient{Kind: model.RcptTo, Name: a, Address: a})
	}
	return it
}

func mailbox(items ...fake.Item) fake.Data {
	return fake.Data{
		Stores:  []source.Store{{Key: janeBox, Kind: "mailbox", DisplayName: "Jane Doe"}},
		Folders: []source.Folder{{StoreKey: janeBox, Path: `Jane Doe\Inbox`, EntryID: "inbox"}},
		Items:   items,
	}
}

func syncWith(t *testing.T, r *Remote, src source.Source, files engine.AttachmentFiles) engine.Result {
	t.Helper()
	ctx := context.Background()
	release, err := r.Lock(ctx)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer release()
	e := &engine.Engine{Src: src, DB: r, Opt: engine.Options{MirrorDeletions: true, MassDeletePercent: 90, MassDeleteMin: 1000, BatchSize: 2,
		BodyMaxChars: 100000, Incremental: true, FullScanEvery: time.Hour, CheckCounts: true, SkipDuplicates: true}}
	if files != nil {
		e.Attach = &engine.Attachments{Files: files, MaxBytes: 1 << 20}
	}
	res, err := e.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}

// The first run after an update to a version that reads other kinds of items scans completely, and only that one: the page has to
// keep the rule of the scan (model.ScanState.ItemRule) with the rest of the state. A client of the version before, at work on the
// schema that the page has migrated already, does not use the complete scan up.
func TestTheRuleOfTheScanIsKeptOnThePage(t *testing.T) {
	e := newPageEnv(t)
	ctx := context.Background()
	r := e.client("JANE01")
	if _, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane Doe", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); err != nil {
		t.Fatal(err)
	}
	src := fake.New(mailbox(mailItem("a", "Budget", 1, "jane@example.com")))
	if res := syncWith(t, r, src, nil); res.FullFolders == 0 || res.ChangeFolders != 0 {
		t.Fatalf("the first run: %+v", res)
	}
	if res := syncWith(t, r, src, nil); res.FullFolders != 0 || res.ChangeFolders == 0 {
		t.Fatalf("the second run scans for changes only: %+v", res)
	}
	// what the version before 0.3.4 writes has no rule
	if _, err := e.conn.Exec(ctx, `UPDATE `+janeSchema+`.scan_state SET item_rule = 0`); err != nil {
		t.Fatal(err)
	}
	if res := syncWith(t, r, src, nil); res.FullFolders == 0 || res.ChangeFolders != 0 {
		t.Fatalf("the first run of the new version: %+v", res)
	}
	if res := syncWith(t, r, src, nil); res.FullFolders != 0 {
		t.Fatalf("once is enough: %+v", res)
	}
}

func TestAClientSyncsItsMailboxThroughThePage(t *testing.T) {
	e := newPageEnv(t)
	ctx := context.Background()
	r := e.client("JANE01")

	h, err := r.Hello(ctx)
	if err != nil || h.API != ingest.APIVersion || h.Version != "9.9.9" || !h.Clients || !h.Server || !h.Password {
		t.Fatalf("hello: %+v %v", h, err)
	}
	if m, err := r.Mailbox(ctx); err != nil || m.Exists || m.Schema != janeSchema {
		t.Fatalf("the mailbox before it is set up: %+v %v", m, err)
	}
	// a store operation before the mailbox is set up
	if _, err := r.Lock(ctx); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("a lock before the set up: %v", err)
	}
	box, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane Doe", Mode: model.MailboxPrivate, Attachments: ingest.AttachServer})
	if err != nil || !box.Exists || box.Mode != model.MailboxPrivate || box.Attachments != ingest.AttachServer || box.Number < 1 || box.Policy.IntervalMinutes != 10 {
		t.Fatalf("set up: %+v %v", box, err)
	}
	boxes, err := e.multi.Mailboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reg model.Mailbox
	for _, b := range boxes {
		if b.Schema == janeSchema {
			reg = b
		}
	}
	if reg.OwnerEmail != "jane@example.com" || reg.Host != "PC-1" || reg.Version != "0.3.2" || reg.AttachmentsDir != filepath.Join(e.attDir, janeSchema) {
		t.Errorf("the register: %+v", reg)
	}

	// the first run: two mails, one with an attachment and HTML
	a1 := mailItem("e1", "Quarterly widgets", 1, "jane@example.com", "bob@example.com")
	a1.Meta.HasAttachments = true
	pdf := []byte("%PDF invented")
	a1.Attachments = []fake.File{{Position: 1, FileName: "report.pdf", Data: pdf}}
	a1.HTML = "<p>invented <b>html</b></p>"
	a2 := mailItem("e2", "Lunch", 2, "jane@example.com")
	src := fake.New(mailbox(a1, a2))
	files, err := NewFiles(ctx, r, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	res := syncWith(t, r, src, files)
	if res.Added != 2 || res.Attachments.Saved != 1 || res.Content.Messages != 2 {
		t.Fatalf("the first run: %+v", res)
	}
	idx := e.clientIndex()
	st, err := idx.Status(ctx, model.AllMail())
	if err != nil || st.Messages != 2 {
		t.Fatalf("the index of the client: %+v %v", st, err)
	}
	sum := md5.Sum(pdf) // #nosec G401
	uid := hex.EncodeToString(sum[:]) + ".pdf"
	if b, err := os.ReadFile(filepath.Join(e.attDir, janeSchema, uid[:2], uid)); err != nil || string(b) != string(pdf) {
		t.Errorf("the attachment on the page: %q %v", b, err)
	}
	var people []string
	if err := e.conn.QueryRow(ctx, `SELECT people FROM `+janeSchema+`.message WHERE entry_id = 'e1'`).Scan(&people); err != nil ||
		!slices.Contains(people, "bob@example.com") || !slices.Contains(people, "carl@example.com") {
		t.Errorf("the people of e1: %v %v", people, err)
	}
	var html string
	if err := e.conn.QueryRow(ctx, `SELECT body_html FROM `+janeSchema+`.message WHERE entry_id = 'e1'`).Scan(&html); err != nil || !strings.Contains(html, "invented") {
		t.Errorf("the HTML of e1: %q %v", html, err)
	}

	// the second run: one mail gone, one new, nothing read twice; the file of the attachment is not uploaded again
	a3 := mailItem("e3", "Again the report", 3, "jane@example.com")
	a3.Meta.HasAttachments = true
	a3.Attachments = []fake.File{{Position: 1, FileName: "copy.pdf", Data: pdf}}
	src.Set(mailbox(a1, a3))
	res = syncWith(t, r, src, files)
	if res.Added != 1 || res.Deleted != 1 || res.Attachments.Saved != 0 || res.Attachments.Known != 1 {
		t.Errorf("the second run: %+v", res)
	}
	if st, _ := idx.Status(ctx, model.AllMail()); st.Messages != 2 {
		t.Errorf("messages after the second run: %d", st.Messages)
	}

	// the lock is the index's: a second client waits; a lease that is not used ends
	release, err := r.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := e.client("JANE01")
	if _, err := other.Lock(ctx); !errors.Is(err, store.ErrLocked) {
		t.Errorf("a second lock: %v", err)
	}
	if err := other.Delete(ctx, []int64{1}); !errors.Is(err, ErrLease) {
		t.Errorf("a write without the lease: %v", err)
	}
	release()
	if _, err := other.Lock(ctx); err != nil {
		t.Errorf("the lock after the release: %v", err)
	}
	e.clock.jump(ingest.LeaseTime + time.Minute)
	if _, err := other.Known(ctx, janeBox); !errors.Is(err, ErrLease) {
		t.Errorf("a lease that ran out: %v", err)
	}

	// the lease of Jane's index does nothing for Kim's
	kim := e.client("KIM01")
	if _, err := kim.SetupMailbox(ctx, ingest.MailboxRequest{Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); err != nil {
		t.Fatal(err)
	}
	relJane, err := r.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	janeLease := r.lease
	r.mu.Unlock()
	kim.mu.Lock()
	kim.lease = janeLease
	kim.mu.Unlock()
	if _, err := kim.Known(ctx, janeBox); !errors.Is(err, ErrLease) {
		t.Errorf("Kim with the lease of Jane's index: %v", err)
	}
	relJane()

	// a mailbox that is not the one of the index
	rel2, err := r.Lock(ctx)
	if err != nil {
		t.Fatalf("lock after the lease ran out (the janitor gives it back): %v", err)
	}
	var mm *store.MailboxMismatch
	if err := r.BindMailbox(ctx, "mailbox:Somebody Else", true); !errors.As(err, &mm) || mm.Bound != janeBox || mm.Got != "mailbox:Somebody Else" {
		t.Errorf("another mailbox: %v", err)
	}
	if err := r.SaveRecipients(ctx, 999999, model.RecipientsUpdate{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message that is gone: %v", err)
	}
	rel2()
}

func TestTheSignInAndTheRefusalsOfAClient(t *testing.T) {
	e := newPageEnv(t)
	ctx := context.Background()

	// a session of the page is traded for a token
	r := NewRemote(e.srv.URL+"/maillens", "PC-2", "0.3.2", "en")
	ask := func(ee string) (ingest.TokenAnswer, error) {
		var out ingest.TokenAnswer
		err := r.do(ctx, http.MethodPost, "/api/client/token", ingest.TokenRequest{Host: "PC-2", Version: "0.3.2"}, &out, map[string]string{"X-Test-Session": ee})
		return out, err
	}
	var pe *PageError
	if err := r.do(ctx, http.MethodPost, "/api/client/token", ingest.TokenRequest{}, nil, map[string]string{"X-Test-Session": "JANE01", "X-Requested-With": ""}); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
		t.Errorf("a token without the header of a client: %v", err)
	}
	if _, err := ask(""); !errors.Is(err, ErrSignedOut) {
		t.Errorf("without a session: %v", err)
	}
	if _, err := ask("BOB01"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Bob is not allowed: %v", err)
	}
	tok, err := ask("JANE01")
	if err != nil || !strings.HasPrefix(tok.Token, pg.ClientTokenPrefix) || tok.Schema != janeSchema || tok.Email != "jane@example.com" {
		t.Fatalf("Jane's token: %+v %v", tok, err)
	}
	r.SetToken(tok.Token)
	if _, err := r.Mailbox(ctx); err != nil {
		t.Errorf("with the token: %v", err)
	}
	var hash []byte
	if err := e.conn.QueryRow(ctx, `SELECT token_hash FROM `+pg.RegistrySchema+`.client WHERE host = 'PC-2'`).Scan(&hash); err != nil || len(hash) != 32 ||
		strings.Contains(string(hash), tok.Token) {
		t.Errorf("the register keeps the hash of the token only: %v", err)
	}

	// a token that is not one, one that was taken back
	bad := NewRemote(e.srv.URL+"/maillens", "PC-2", "0.3.2", "en")
	bad.SetToken("mlc_nothing")
	if _, err := bad.Mailbox(ctx); !errors.Is(err, ErrSignedOut) {
		t.Errorf("a made-up token: %v", err)
	}
	if err := r.Revoke(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Mailbox(ctx); !errors.Is(err, ErrSignedOut) {
		t.Errorf("a token that was taken back: %v", err)
	}

	// an account that is no longer allowed, and one that is no longer active
	e.cfg.Clients.Allowed = []string{"SOMEBODY"}
	e.start()
	jane := NewRemote(e.srv.URL+"/maillens", "PC-1", "0.3.2", "en")
	tok2, _ := e.home.IssueClientToken(ctx, "JANE01", "PC-1", "0.3.2")
	jane.SetToken(tok2)
	if _, err := jane.Mailbox(ctx); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Jane, no longer allowed: %v", err)
	}
	e.cfg.Clients.Allowed = []string{"JANE01", "GONE01"}
	e.start()
	gone := NewRemote(e.srv.URL+"/maillens", "PC-1", "0.3.2", "en")
	tok3, _ := e.home.IssueClientToken(ctx, "GONE01", "PC-1", "0.3.2")
	gone.SetToken(tok3)
	if _, err := gone.Mailbox(ctx); !errors.Is(err, ErrSignedOut) {
		t.Errorf("an account that is not active: %v", err)
	}
	// a token that was not used for clients.token_days ends
	if _, err := e.conn.Exec(ctx, `UPDATE `+pg.RegistrySchema+`.client SET seen_at = now() - interval '91 days'`); err != nil {
		t.Fatal(err)
	}
	old := NewRemote(e.srv.URL+"/maillens", "PC-1", "0.3.2", "en")
	old.SetToken(tok2)
	if _, err := old.Mailbox(ctx); !errors.Is(err, ErrSignedOut) {
		t.Errorf("a token that was not used for long: %v", err)
	}

	// clients off: everything but the hello says so
	e.cfg.Clients.Enabled = false
	e.start()
	off := e.client("JANE01")
	if _, err := off.Mailbox(ctx); !errors.Is(err, ErrOff) {
		t.Errorf("clients off: %v", err)
	}
	if h, err := off.Hello(ctx); err != nil || h.Clients {
		t.Errorf("the hello with clients off: %+v %v", h, err)
	}
}

func TestTheMailboxOfAClientAndItsFiles(t *testing.T) {
	e := newPageEnv(t)
	ctx := context.Background()
	r := e.client("JANE01")
	for name, req := range map[string]ingest.MailboxRequest{
		"no mode":             {Attachments: ingest.AttachNone},
		"a mode that is none": {Mode: "public", Attachments: ingest.AttachNone},
		"no attachments mode": {Mode: model.MailboxShared},
		"a folder with a NUL": {Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `\\pc\x` + "\x00"},
		"a folder of a disk":  {Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `D:\Programs\MailLens\attachments`},
		"a device path":       {Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `\\?\D:\x`},
		"a share and ..":      {Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `\\pc\share\..\..\x`},
		"no share name":       {Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `\\pc`},
	} {
		var pe *PageError
		if _, err := r.SetupMailbox(ctx, req); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a folder of the client's own; then the mode changes when the client asks for another one
	box, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane", Mode: model.MailboxShared, Attachments: ingest.AttachFolder, Folder: `\\pc-1\mail`})
	if err != nil || box.Attachments != ingest.AttachFolder || box.Folder != `\\pc-1\mail` || box.Mode != model.MailboxShared {
		t.Fatalf("a folder of its own: %+v %v", box, err)
	}
	// a folder the pages cannot reach: the files stay with the client, the pages list them without a download
	if box, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane", Mode: model.MailboxShared, Attachments: ingest.AttachFolder}); err != nil || box.Attachments != ingest.AttachNone {
		t.Errorf("a folder the pages cannot reach: %+v %v", box, err)
	}
	box, err = r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone})
	if err != nil || box.Attachments != ingest.AttachNone || box.Mode != model.MailboxPrivate {
		t.Fatalf("none, private: %+v %v", box, err)
	}

	// an account without an address: the pages could not tell that the mailbox is theirs
	nora := e.client("NOMAIL1")
	var noAddr *PageError
	if _, err := nora.SetupMailbox(ctx, ingest.MailboxRequest{Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); !errors.As(err, &noAddr) || noAddr.Code != ingest.CodeBadRequest {
		t.Errorf("an account without an address: %v", err)
	}

	// files: only under the lease, only the file the uid names, no larger than clients.max_upload_mb
	if _, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachServer}); err != nil {
		t.Fatal(err)
	}
	files, err := NewFiles(ctx, r, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stage := func(data []byte) string {
		p, _ := files.TempPath()
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := files.Commit(stage([]byte("x")), "txt"); !errors.Is(err, ErrLease) {
		t.Errorf("an upload without the lease: %v", err)
	}
	release, err := r.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	st, err := files.Commit(stage([]byte("hello")), ".TXT")
	if err != nil || !st.New || st.Type != "txt" || st.Size != 5 {
		t.Errorf("an upload: %+v %v", st, err)
	}
	if st2, err := files.Commit(stage([]byte("hello")), "txt"); err != nil || st2.New || st2.UID != st.UID {
		t.Errorf("the same file again: %+v %v", st2, err)
	}
	var pe *PageError
	if err := files.put("00000000000000000000000000000000.txt", strings.NewReader("not that"), 8, nil); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
		t.Errorf("a file that is not the one its uid names: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.attDir, janeSchema, "00", "00000000000000000000000000000000.txt")); err == nil {
		t.Error("the wrong file was kept")
	}
	big := make([]byte, 1<<20+1)
	if _, err := files.Commit(stage(big), "bin"); !errors.As(err, &pe) || pe.Code != ingest.CodeTooLarge {
		t.Errorf("a file that is too large: %v", err)
	}
	if free, err := files.FreeBytes(); err != nil || free <= 0 {
		t.Errorf("the free space of the page: %d %v", free, err)
	}

	// the program of the page, with its version and SHA-256
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.base+"/api/client/program", nil)
	r.headers(req)
	resp, err := r.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	want := sha256.Sum256([]byte("the program of the page"))
	if resp.StatusCode != 200 || string(body) != "the program of the page" || resp.Header.Get(ingest.SHA256Header) != hex.EncodeToString(want[:]) || resp.Header.Get(ingest.VersionHeader) != "9.9.9" {
		t.Errorf("the program: %d %q %v", resp.StatusCode, body, resp.Header)
	}
}
