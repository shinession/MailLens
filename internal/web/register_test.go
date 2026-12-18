package web

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/access"
	"maillens/internal/accounts"
	"maillens/internal/attach"
	"maillens/internal/auth"
	"maillens/internal/model"
	"maillens/internal/store/pg"
)

// The page of a register against the scratch PostgreSQL of MAILLENS_TEST_PG: two indexes, maillens_web_a (Olive's, the
// mailbox of this process) and maillens_web_b (Una's), and the register, all dropped before and after. The people are the
// ones of newEnv. A is private at first, B is shared.
type regEnv struct {
	*env
	multi  *pg.Multi
	na, nb int
	ids    map[string]int64
	dirA   *attach.Dir
	dirB   *attach.Dir
	uidA   string
	uidB   string
	opener *opener
}

const eeBen = "BE05E05" // owns nothing, part of b2 only

func newRegEnv(t *testing.T) *regEnv {
	t.Helper()
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set: the PostgreSQL tests are skipped")
	}
	ctx := context.Background()
	open := func(schema string) *pg.DB {
		d, err := pg.OpenDSN(ctx, dsn, schema, 5000, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	a, b := open("maillens_web_a"), open("maillens_web_b")
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schemaOf := map[*pg.DB]string{a: "maillens_web_a", b: "maillens_web_b"}
	exec := func(d *pg.DB, sql string, args ...any) error {
		_, err := conn.Exec(ctx, strings.ReplaceAll(sql, "{s}", schemaOf[d]), args...)
		return err
	}
	drop := func() {
		for _, s := range []string{"maillens_web_a", "maillens_web_b", pg.RegistrySchema} {
			_, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+s+` CASCADE`)
		}
	}
	t.Cleanup(func() { conn.Close(context.Background()) }) // runs after the drop below, which is registered later
	drop()
	t.Cleanup(drop)
	r := &regEnv{ids: map[string]int64{}}
	r.dirA, r.uidA = attachmentFolder(t, "%PDF of A")
	r.dirB, r.uidB = attachmentFolder(t, "%PDF of B")
	type row struct {
		db              *pg.DB
		entry, subject  string
		people          []string
		unread          bool
		bcc, attachment string
	}
	rows := []row{
		{a, "a1", "Olive and Una", []string{"owner@example.com", "una@example.com"}, true, "", r.uidA},
		{a, "a2", "Olive alone", []string{"owner@example.com"}, true, "", ""},
		{b, "b1", "Una to Olive", []string{"una@example.com", "owner@example.com"}, true, "Secret Sam", r.uidB},
		{b, "b2", "Una and Ben", []string{"una@example.com", "ben@example.com"}, true, "", ""},
	}
	for _, d := range []*pg.DB{a, b} {
		if err := d.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for i, x := range rows {
		m := model.Message{StoreKey: "mailbox:test", Meta: model.Meta{EntryID: x.entry, FolderPath: `box\Inbox`, Subject: x.subject,
			SenderEmail: x.people[0], ReceivedAt: time.Date(2026, 12, 1+i, 9, 0, 0, 0, time.UTC), InternetMessageID: "<" + x.entry + "@example.com>",
			HasAttachments: x.attachment != ""}, Content: model.Content{Body: "text of " + x.entry, BccNames: x.bcc}}
		if err := x.db.Upsert(ctx, []model.Message{m}); err != nil {
			t.Fatal(err)
		}
		if err := exec(x.db, `UPDATE {s}.message SET people = $2, unread = $3 WHERE entry_id = $1`, x.entry, x.people, x.unread); err != nil {
			t.Fatal(err)
		}
		if x.attachment != "" {
			if err := exec(x.db, `INSERT INTO {s}.attachment (uid, md5, type, size_bytes) VALUES ($1, left($1, 32), 'pdf', 9)`, x.attachment); err != nil {
				t.Fatal(err)
			}
			if err := exec(x.db, `INSERT INTO {s}.message_attachment (message_id, position, file_name, size_bytes, uid, state)
				SELECT id, 1, 'report.pdf', 9, $2, 'saved' FROM {s}.message WHERE entry_id = $1`, x.entry, x.attachment); err != nil {
				t.Fatal(err)
			}
		}
	}
	ba, err := a.Register(ctx, pg.Registration{Name: "Box A", OwnerEmail: "owner@example.com", Mode: model.MailboxPrivate})
	if err != nil {
		t.Fatal(err)
	}
	bb, err := b.Register(ctx, pg.Registration{Name: "Box B", OwnerEmail: "una@example.com", Mode: model.MailboxShared})
	if err != nil {
		t.Fatal(err)
	}
	r.na, r.nb = ba.Number, bb.Number
	for _, x := range []struct {
		d *pg.DB
		n int
	}{{a, r.na}, {b, r.nb}} {
		for _, e := range []string{"a1", "a2", "b1", "b2"} {
			var id int64
			if err := conn.QueryRow(ctx, `SELECT id FROM `+schemaOf[x.d]+`.message WHERE entry_id = $1`, e).Scan(&id); err == nil {
				r.ids[e] = model.GlobalID(x.n, id)
			}
		}
	}
	r.multi = pg.NewMulti(a, r.na)

	users := &fakeUsers{m: map[string]accounts.Account{
		eeOwner: {EE: eeOwner, Name: "Olive Owner", Email: " Owner@Example.com ", Activated: true},
		eeUna:   {EE: eeUna, Name: "Una Person", Email: "Una@Example.com", Activated: true},
		eeNoMel: {EE: eeNoMel, Name: "Nina NoMail", Email: "", Activated: true},
		eeBen:   {EE: eeBen, Name: "Ben Person", Email: "ben@example.com", Activated: true},
	}}
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := auth.NewService(auth.Settings{
		BasePath: base, Log: log, Directory: fakeDirectory{}, PasswordLogin: true,
		Authorizer:     &access.Resolver{Users: users, OwnerEmail: "owner@example.com", Mailboxes: r.multi},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		LocalAddrs: func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr(thisComputer)}
		},
	})
	files := map[int]AttachmentOpener{r.na: r.dirA, r.nb: r.dirB}
	r.opener = &opener{}
	users.m[eeGone] = accounts.Account{EE: eeGone, Name: "Greg Gone", Email: "greg@example.com", Activated: false}
	s, err := New(Options{Reader: r.multi, Register: r.multi, Log: log, PageSize: 25, Version: "9.9.9", BasePath: base, Auth: svc,
		FilesOf: func(n int) AttachmentOpener { return files[n] }, OpenMessage: r.opener.open, Accounts: &fakeFinder{users: users}})
	if err != nil {
		t.Fatal(err)
	}
	r.env = &env{t: t, h: s.Handler(), svc: svc, users: users, log: logs}
	return r
}

func (r *regEnv) search(sid string) map[string]hitDTO {
	r.t.Helper()
	var out searchResponse
	decode(r.t, r.get(base+"/api/search?sort=date", sid), &out)
	got := map[string]hitDTO{}
	for _, h := range out.Hits {
		for e, id := range r.ids {
			if id == h.ID {
				got[e] = h
			}
		}
	}
	return got
}

func (r *regEnv) setMode(sid string, number int, body string, hdr ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/mailbox/%d/mode", base, number), strings.NewReader(body))
	req.Host = "mail.example.com"
	req.Header.Set("X-Requested-With", auth.RequestedWith)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: "maillens_session", Value: sid})
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func keys(m map[string]hitDTO) string {
	var out []string
	for _, e := range []string{"a1", "a2", "b1", "b2"} {
		if _, ok := m[e]; ok {
			out = append(out, e)
		}
	}
	return strings.Join(out, ",")
}

func TestThePageOfARegisterShowsEachPersonTheirMailboxes(t *testing.T) {
	r := newRegEnv(t)
	olive, una, nina := r.session(eeOwner), r.session(eeUna), r.session(eeNoMel)

	// Olive: all of her A, b1 of Una's shared B (she is part of it), labelled; her read state only
	hits := r.search(olive)
	if keys(hits) != "a1,a2,b1" {
		t.Fatalf("Olive sees %s", keys(hits))
	}
	if hits["a1"].Mailbox != "" || !hits["a1"].Unread || hits["b1"].Mailbox != "Box B" || hits["b1"].Unread {
		t.Errorf("Olive: a1 %+v, b1 %+v", hits["a1"], hits["b1"])
	}
	// Una: nothing of Olive's private A; her own B without a label (she sees one mailbox only)
	hits = r.search(una)
	if keys(hits) != "b1,b2" || hits["b1"].Mailbox != "" || !hits["b2"].Unread {
		t.Errorf("Una sees %s %+v", keys(hits), hits)
	}
	if hits := r.search(nina); len(hits) != 0 {
		t.Errorf("an account without an address sees %s", keys(hits))
	}
	// Ben owns nothing and sees mail of one mailbox only: no label
	if hits := r.search(r.session(eeBen)); keys(hits) != "b2" || hits["b2"].Mailbox != "" {
		t.Errorf("Ben sees %s %+v", keys(hits), hits)
	}

	// only Olive may change who sees A, only from the page, only to a mode that exists
	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
	}{
		"Una":                 {r.setMode(una, r.na, `{"mode":"shared"}`), 403},
		"nobody":              {r.setMode("", r.na, `{"mode":"shared"}`), 401},
		"without the header":  {r.setMode(olive, r.na, `{"mode":"shared"}`, "X-Requested-With", ""), 403},
		"from another site":   {r.setMode(olive, r.na, `{"mode":"shared"}`, "Origin", "http://evil.example"), 403},
		"a mode that is not":  {r.setMode(olive, r.na, `{"mode":"public"}`), 400},
		"no body":             {r.setMode(olive, r.na, ``), 400},
		"a mailbox not there": {r.setMode(olive, 4000, `{"mode":"shared"}`), 403},
		"not a number":        {r.setMode(olive, 0, `{"mode":"shared"}`), 400},
	} {
		if c.rec.Code != c.code {
			t.Errorf("%s: %d %s", name, c.rec.Code, c.rec.Body)
		}
	}
	if hits := r.search(una); keys(hits) != "b1,b2" {
		t.Fatalf("a refused change changed something: %s", keys(hits))
	}
	if rec := r.setMode(olive, r.na, `{"mode":"shared"}`); rec.Code != 200 {
		t.Fatalf("Olive: %d %s", rec.Code, rec.Body)
	}
	// now Una sees a1 of A, labelled; b1 stays hers (her own mailbox comes first)
	hits = r.search(una)
	if keys(hits) != "a1,b1,b2" || hits["a1"].Mailbox != "Box A" || hits["a1"].Unread || hits["b1"].Mailbox != "" {
		t.Errorf("Una after the change: %s %+v", keys(hits), hits)
	}
	if !strings.Contains(r.log.String(), "the mode of a mailbox was changed") || strings.Contains(r.log.String(), "example.com") {
		t.Errorf("the log: %s", r.log.String())
	}
}

func TestOnThePageOfARegisterTheOwnerOnlyPartsFollowTheMailbox(t *testing.T) {
	r := newRegEnv(t)
	olive, una := r.session(eeOwner), r.session(eeUna)

	// b1 is Una's: Olive is part of it but does not see its Bcc list or its read state; Una does
	var m messageDTO
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["b1"]), olive), &m)
	if m.Bcc != "" || m.Unread || m.Mailbox != "Box B" || m.OpenOutlook {
		t.Errorf("b1 for Olive: bcc %q unread %v mailbox %q outlook %v", m.Bcc, m.Unread, m.Mailbox, m.OpenOutlook)
	}
	m = messageDTO{}
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["b1"]), una), &m)
	if m.Bcc != "Secret Sam" || !m.Unread || m.Mailbox != "" {
		t.Errorf("b1 for Una: bcc %q unread %v mailbox %q", m.Bcc, m.Unread, m.Mailbox)
	}
	// a2 is Olive's alone: for Una it does not exist
	if rec := r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["a2"]), una); rec.Code != 404 {
		t.Errorf("a2 for Una: %d", rec.Code)
	}
	// the attachment of each message comes from the folder of its own mailbox
	if len(m.AttachmentFiles) != 1 || m.AttachmentFiles[0].URL == "" {
		t.Fatalf("b1 attachments: %+v", m.AttachmentFiles)
	}
	if rec := r.get(m.AttachmentFiles[0].URL, una); rec.Code != 200 || rec.Body.String() != "%PDF of B" {
		t.Errorf("the attachment of b1: %d %q", rec.Code, rec.Body)
	}
	m = messageDTO{}
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["a1"]), olive), &m)
	if len(m.AttachmentFiles) != 1 {
		t.Fatalf("a1 attachments: %+v", m.AttachmentFiles)
	}
	if rec := r.get(m.AttachmentFiles[0].URL, olive); rec.Code != 200 || rec.Body.String() != "%PDF of A" {
		t.Errorf("the attachment of a1: %d %q", rec.Code, rec.Body)
	}
	if rec := r.get(m.AttachmentFiles[0].URL, una); rec.Code != 404 { // a1 is not Una's while A is private
		t.Errorf("the attachment of a1 for Una: %d", rec.Code)
	}

	// the status: each owner gets their own mailbox, and the answer for one is never served to the other from the cache
	var st statusDTO
	decode(t, r.get(base+"/api/status", olive), &st)
	if !st.Admin || st.Number != r.na || st.Messages != 2 || len(st.Mailboxes) != 1 || st.Mailboxes[0].Mode != model.MailboxPrivate {
		t.Errorf("Olive's status: %+v", st)
	}
	st = statusDTO{}
	decode(t, r.get(base+"/api/status", una), &st)
	if !st.Admin || st.Number != r.nb || st.Messages != 2 || len(st.Mailboxes) != 1 || st.Mailboxes[0].Name != "Box B" {
		t.Errorf("Una's status: %+v", st)
	}
}

func TestOnThePageOfARegisterOutlookOpensOnlyTheMailboxOfThisProcess(t *testing.T) {
	r := newRegEnv(t)
	olive, una := r.session(eeOwner), r.session(eeUna)
	if rec := r.setMode(olive, r.na, `{"mode":"shared"}`); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	open := func(sid, entry string) int {
		return r.from(http.MethodPost, fmt.Sprintf("%s/api/message/%d/open", base, r.ids[entry]), sid, thisComputer).Code
	}
	var m messageDTO
	decode(t, r.from(http.MethodGet, fmt.Sprintf("%s/api/message/%d", base, r.ids["a1"]), olive, thisComputer), &m)
	if !m.OpenOutlook {
		t.Error("Olive at this computer is not offered to open a1 of the mailbox of this process")
	}
	m = messageDTO{}
	decode(t, r.from(http.MethodGet, fmt.Sprintf("%s/api/message/%d", base, r.ids["b1"]), olive, thisComputer), &m)
	if m.OpenOutlook {
		t.Error("b1 of Una's mailbox is offered for the Outlook of this computer")
	}
	m = messageDTO{}
	decode(t, r.from(http.MethodGet, fmt.Sprintf("%s/api/message/%d", base, r.ids["b1"]), una, thisComputer), &m)
	if m.OpenOutlook || m.Bcc != "Secret Sam" {
		t.Errorf("Una owns b1, but its Outlook is not on this computer: outlook %v bcc %q", m.OpenOutlook, m.Bcc)
	}
	// Una owns B, but its Outlook is not here; Olive is part of b1, but it is not in her Outlook
	for name, code := range map[string]int{"Una b1": open(una, "b1"), "Una a1": open(una, "a1"), "Olive b1": open(olive, "b1")} {
		if code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	if r.opener.count() != 0 {
		t.Fatalf("Outlook was asked %d time(s)", r.opener.count())
	}
	if code := open(olive, "a1"); code != 200 || r.opener.count() != 1 {
		t.Errorf("Olive a1: %d, %d call(s)", code, r.opener.count())
	}
}

func TestTheCacheKeyOfAScopeOfARegisterNamesEveryMailbox(t *testing.T) {
	keys := map[string]model.Scope{}
	for _, sc := range []model.Scope{
		{Mailboxes: map[int]model.Scope{1: model.AllMail()}},
		{Mailboxes: map[int]model.Scope{2: model.AllMail()}},
		{Mailboxes: map[int]model.Scope{1: model.AllMail(), 2: model.MailOf("a@example.com")}},
		{Mailboxes: map[int]model.Scope{1: model.AllMail(), 2: model.MailOf("b@example.com")}},
		{Mailboxes: map[int]model.Scope{1: model.AllMail(), 2: {}}},
		{Mailboxes: map[int]model.Scope{1: model.AllMail()}, All: true},
		{Mailboxes: map[int]model.Scope{}},
		model.AllMail(),
		model.MailOf("a@example.com"),
	} {
		k := scopeKey(sc)
		if prev, ok := keys[k]; ok && !(prev.All == sc.All && fmt.Sprint(prev.Mailboxes) == fmt.Sprint(sc.Mailboxes)) {
			t.Errorf("%+v and %+v share the key %q", prev, sc, k)
		}
		keys[k] = sc
	}
	a := scopeKey(model.Scope{Mailboxes: map[int]model.Scope{1: model.AllMail(), 2: model.MailOf("a@example.com")}})
	b := scopeKey(model.Scope{Mailboxes: map[int]model.Scope{2: model.MailOf("a@example.com"), 1: model.AllMail()}})
	if a != b {
		t.Errorf("the same scope has two keys: %q %q", a, b)
	}
}
