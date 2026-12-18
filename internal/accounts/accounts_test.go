package accounts

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/config"
)

func TestSameEmailIgnoresCaseAndSpacesAndNeverMatchesEmpty(t *testing.T) {
	if !SameEmail(" Jane.Doe@Example.com ", "jane.doe@example.COM") {
		t.Error("the same address in another spelling")
	}
	if SameEmail("jane@example.com", "jane2@example.com") || SameEmail("jane@example.com", "jane@example.org") {
		t.Error("different addresses")
	}
	if SameEmail("", "") || SameEmail("  ", "") || SameEmail("", "a@b") {
		t.Error("an empty address matches nothing, not even another empty one")
	}
}

func TestTheStatementNamesTheTableQuotedAndNeverReadsThePasswordColumn(t *testing.T) {
	sql, err := selectSQL("", "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, `FROM "T_USER_ALL"`) {
		t.Errorf("the table is quoted: %s", sql)
	}
	// what is read is what the program needs: neither the password nor the identifier of the record (which only breaks a
	// tie between two records of the same time, in the ORDER BY)
	selected := sql[:strings.Index(sql, "FROM")]
	if strings.Contains(strings.ToLower(sql), "password") || strings.Contains(selected, "HashID") {
		t.Errorf("only what is needed is read: %s", sql)
	}
	if !strings.Contains(sql, `"UpdateDate" DESC NULLS LAST, "HashID" DESC NULLS LAST`) {
		t.Errorf("two records of the same time must have one winner: %s", sql)
	}
	sql, err = selectSQL("auth", "t_user_all")
	if err != nil || !strings.Contains(sql, `FROM "auth"."t_user_all"`) {
		t.Errorf("schema and table: %v %s", err, sql)
	}
	for _, bad := range [][2]string{{"", `T"x`}, {"", "a b"}, {"", ""}, {`a"b`, "t"}, {"s", "t;drop"}, {"", "x.y"}, {"1a", "t"}} {
		if _, err := selectSQL(bad[0], bad[1]); err == nil {
			t.Errorf("%q.%q must be refused", bad[0], bad[1])
		}
	}
}

// ---- the cache ----

type fakeSource struct {
	calls atomic.Int32
	accts map[string]Account
	err   error
}

func (f *fakeSource) ByEE(_ context.Context, ee string) (Account, bool, error) {
	f.calls.Add(1)
	if f.err != nil {
		return Account{}, false, f.err
	}
	a, ok := f.accts[strings.ToUpper(strings.TrimSpace(ee))]
	return a, ok, nil
}

func newDir(src Source, ttl time.Duration) (*Directory, *time.Time) {
	d := NewDirectory(src, ttl)
	now := time.Unix(1_700_000_000, 0)
	d.now = func() time.Time { return now }
	return d, &now
}

func TestTheDirectoryRemembersForTheTimeToLiveOnly(t *testing.T) {
	src := &fakeSource{accts: map[string]Account{"AB12C34": {EE: "AB12C34", Name: "Jane", Email: "jane@example.com", Activated: true}}}
	d, now := newDir(src, time.Minute)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		a, ok, err := d.Lookup(ctx, " ab12c34 ")
		if err != nil || !ok || a.Email != "jane@example.com" {
			t.Fatalf("lookup %d: %+v %v %v", i, a, ok, err)
		}
	}
	if n := src.calls.Load(); n != 1 {
		t.Errorf("the table was asked %d times for the same person within the minute", n)
	}
	*now = now.Add(61 * time.Second)
	src.accts["AB12C34"] = Account{EE: "AB12C34", Name: "Jane", Email: "jane@example.com", Activated: false}
	a, ok, err := d.Lookup(ctx, "AB12C34")
	if err != nil || !ok || a.Activated || src.calls.Load() != 2 {
		t.Errorf("after the time to live the change is seen: %+v %v %v calls=%d", a, ok, err, src.calls.Load())
	}
}

func TestTheDirectoryRemembersWhoIsUnknownTooButNotAFailure(t *testing.T) {
	src := &fakeSource{accts: map[string]Account{}}
	d, _ := newDir(src, time.Minute)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, ok, err := d.Lookup(ctx, "NOBODY"); ok || err != nil {
			t.Fatalf("%v %v", ok, err)
		}
	}
	if src.calls.Load() != 1 {
		t.Errorf("an unknown code is remembered too, calls=%d", src.calls.Load())
	}

	boom := errors.New("connection refused")
	src2 := &fakeSource{err: boom}
	d2, _ := newDir(src2, time.Minute)
	for i := 1; i <= 3; i++ {
		if _, _, err := d2.Lookup(ctx, "AB12C34"); !errors.Is(err, boom) {
			t.Fatalf("a failure is returned, not hidden: %v", err)
		}
		if src2.calls.Load() != int32(i) {
			t.Errorf("a failure must not be remembered: calls=%d after %d lookups", src2.calls.Load(), i)
		}
	}
	src2.err = nil
	src2.accts = map[string]Account{"AB12C34": {EE: "AB12C34", Activated: true}}
	if a, ok, err := d2.Lookup(ctx, "AB12C34"); err != nil || !ok || !a.Activated {
		t.Errorf("when the table answers again the next lookup works: %v %v %v", a, ok, err)
	}
}

func TestTheDirectoryIgnoresEmptyCodesAndForgets(t *testing.T) {
	src := &fakeSource{accts: map[string]Account{"AB12C34": {EE: "AB12C34", Activated: true}}}
	d, _ := newDir(src, time.Hour)
	ctx := context.Background()
	if _, ok, err := d.Lookup(ctx, "  "); ok || err != nil || src.calls.Load() != 0 {
		t.Errorf("an empty code is not asked: %v %v calls=%d", ok, err, src.calls.Load())
	}
	_, _, _ = d.Lookup(ctx, "AB12C34")
	d.Forget("ab12c34")
	_, _, _ = d.Lookup(ctx, "AB12C34")
	if src.calls.Load() != 2 {
		t.Errorf("a forgotten code is asked again, calls=%d", src.calls.Load())
	}
}

func TestTheDirectoryDoesNotGrowWithoutLimit(t *testing.T) {
	src := &fakeSource{accts: map[string]Account{}}
	d, _ := newDir(src, time.Hour)
	ctx := context.Background()
	for i := 0; i < maxCached+50; i++ {
		_, _, _ = d.Lookup(ctx, "E"+strconv.Itoa(i))
	}
	d.mu.Lock()
	n := len(d.cache)
	d.mu.Unlock()
	if n > maxCached {
		t.Errorf("%d entries remembered, the limit is %d", n, maxCached)
	}
}

// ---- the table, on a scratch PostgreSQL ----

const usersSchema = "maillens_it_users"

// scratchConn connects to the scratch PostgreSQL (MAILLENS_TEST_PG, see internal/store/pg) and creates a table with the
// structure of T_USER_ALL in its own schema, which it drops before and after. Every person in it is invented.
func scratchConn(t *testing.T) (*pgx.Conn, config.Users) {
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
	drop := func() { _, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+usersSchema+` CASCADE`) }
	drop()
	t.Cleanup(func() { drop(); _ = conn.Close(context.Background()) })
	for _, stmt := range []string{
		`CREATE SCHEMA ` + usersSchema,
		`CREATE TABLE ` + usersSchema + `."T_USER_ALL" (
			"HashID" varchar(32) NOT NULL, "Email" varchar(50), "Name" varchar(50), "HashPassword" varchar(20), "Type" varchar(10),
			"UpdateDate" timestamp, ee_code varchar(10), phone_num text, is_company_email boolean, activated boolean)`,
		`INSERT INTO ` + usersSchema + `."T_USER_ALL" ("HashID", "Email", "Name", "HashPassword", "Type", "UpdateDate", ee_code, activated) VALUES
			('h1', 'jane.old@example.com', 'Jane Doe',  'x', 'user',  '2026-01-01 08:00', 'AB12C34', true),
			('h2', 'jane.doe@example.com', 'Jane Doe',  'x', 'user',  '2026-06-01 08:00', 'AB12C34', true),
			('h3', 'bob@example.com',      'Bob Roe',   'x', 'admin', '2026-03-01 08:00', 'cd56e78 ', true),
			('h4', 'bob@example.com',      'Bob Roe',   'x', 'admin', '2026-09-01 08:00', 'cd56e78 ', false),
			('h5', NULL,                   NULL,        'x', NULL,    NULL,                'ef90g12', NULL),
			('h6', ' pad@example.com ',    'Pad Person','x', 'user',  '2026-02-01 08:00', 'GH34I56', true)`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pw, _ := u.User.Password()
	users := config.Users{
		Host: u.Hostname(), Port: port, Database: strings.TrimPrefix(u.Path, "/"), User: u.User.Username(), Password: pw,
		SSLMode: u.Query().Get("sslmode"), Schema: usersSchema, Table: "T_USER_ALL",
	}
	return conn, users
}

func TestTheNewestRecordOfAPersonIsTheAccount(t *testing.T) {
	conn, _ := scratchConn(t)
	r, err := NewReader(conn, usersSchema, "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	a, ok, err := r.ByEE(ctx, "AB12C34")
	if err != nil || !ok || a.Email != "jane.doe@example.com" || !a.Activated || a.Name != "Jane Doe" || a.EE != "AB12C34" {
		t.Errorf("the newer record wins: %+v %v %v", a, ok, err)
	}
	// the newer record of Bob deactivated him, though an older one was active
	a, ok, err = r.ByEE(ctx, "CD56E78")
	if err != nil || !ok || a.Activated || a.EE != "cd56e78" {
		t.Errorf("the code is compared without case and spaces, and the newest record decides: %+v %v %v", a, ok, err)
	}
	// NULL columns become empty and false
	a, ok, err = r.ByEE(ctx, "ef90g12")
	if err != nil || !ok || a.Email != "" || a.Name != "" || a.Activated {
		t.Errorf("NULLs: %+v %v %v", a, ok, err)
	}
	// the address is trimmed
	if a, _, _ := r.ByEE(ctx, "gh34i56"); a.Email != "pad@example.com" {
		t.Errorf("trim: %q", a.Email)
	}
	if _, ok, err := r.ByEE(ctx, "ZZ00Z00"); ok || err != nil {
		t.Errorf("an unknown code: %v %v", ok, err)
	}
	if _, ok, err := r.ByEE(ctx, "   "); ok || err != nil {
		t.Errorf("an empty code: %v %v", ok, err)
	}
	// a code is data, never SQL
	if _, ok, err := r.ByEE(ctx, `x' OR '1'='1`); ok || err != nil {
		t.Errorf("injection: %v %v", ok, err)
	}
}

// Two records of the same person with the same time have one winner, and the two statements agree on it.
func TestTwoRecordsOfTheSameTimeHaveOneWinner(t *testing.T) {
	conn, _ := scratchConn(t)
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `INSERT INTO `+usersSchema+`."T_USER_ALL" ("HashID", "Email", "Name", "HashPassword", "Type", "UpdateDate", ee_code, activated) VALUES
		('h8', 'first@example.com',  'Tie One', 'x', 'user', '2026-08-01 08:00', 'TT00T00', true),
		('h9', 'second@example.com', 'Tie One', 'x', 'user', '2026-08-01 08:00', 'TT00T00', false),
		('h0', 'third@example.com',  'Tie One', 'x', 'user', '2026-08-01 08:00', 'TT00T00', true)`); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(conn, usersSchema, "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ { // always the same one
		a, ok, err := r.ByEE(ctx, "TT00T00")
		if err != nil || !ok || a.Email != "second@example.com" || a.Activated {
			t.Fatalf("the record with the highest identifier wins: %+v %v %v", a, ok, err)
		}
	}
	for email, want := range map[string]int{"first@example.com": 0, "second@example.com": 0, "third@example.com": 0} {
		if n, err := r.ActiveWithEmail(ctx, email); err != nil || n != want {
			t.Errorf("%s: the count agrees with the account: %d %v, want %d", email, n, err, want)
		}
	}
}

func TestHowManyActiveAccountsHaveAnAddress(t *testing.T) {
	conn, _ := scratchConn(t)
	r, err := NewReader(conn, usersSchema, "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for email, want := range map[string]int{
		"jane.doe@example.com":    1, // the newest record of Jane
		"  JANE.DOE@Example.COM ": 1, // case and spaces do not count
		"jane.old@example.com":    0, // an address the newest record no longer has
		"bob@example.com":         0, // the newest record of Bob is not active
		"pad@example.com":         1, // stored with spaces
		"nobody@example.com":      0,
		"":                        0, // an empty address matches nobody, not even the record that has none
		"   ":                     0,
		`x' OR '1'='1`:            0, // data, never SQL
	} {
		if n, err := r.ActiveWithEmail(ctx, email); err != nil || n != want {
			t.Errorf("%q: %d %v, want %d", email, n, err, want)
		}
	}
	// two people who share an address are both found
	if _, err := conn.Exec(ctx, `INSERT INTO `+usersSchema+`."T_USER_ALL" ("HashID", "Email", "Name", "HashPassword", "Type", "UpdateDate", ee_code, activated)
		VALUES ('h7', 'Jane.Doe@example.com', 'Jane Two', 'x', 'user', '2026-07-01 08:00', 'JJ00J00', true)`); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.ActiveWithEmail(ctx, "jane.doe@example.com"); n != 2 {
		t.Errorf("two accounts: %d", n)
	}
	// a table that is not there is an error, not "nobody"
	r2, _ := NewReader(conn, "", "T_NOT_THERE")
	if _, err := r2.ActiveWithEmail(ctx, "a@example.com"); err == nil {
		t.Error("a missing table must be an error")
	}
}

func TestTheTableIsFoundThroughTheSearchPathWhenNoSchemaIsGiven(t *testing.T) {
	conn, _ := scratchConn(t)
	if _, err := conn.Exec(context.Background(), `SET search_path TO `+usersSchema); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(conn, "", "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	if a, ok, err := r.ByEE(context.Background(), "AB12C34"); err != nil || !ok || a.Email != "jane.doe@example.com" {
		t.Errorf("%+v %v %v", a, ok, err)
	}
	// a table that does not exist is an error, not "nobody"
	r2, _ := NewReader(conn, "", "T_NOT_THERE")
	if _, _, err := r2.ByEE(context.Background(), "AB12C34"); err == nil {
		t.Error("a missing table must be an error")
	}
}

func TestOpenConnectsWithTheSettingsAndShowsNoPassword(t *testing.T) {
	_, users := scratchConn(t)
	ctx := context.Background()
	r, err := Open(ctx, users, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if a, ok, err := r.ByEE(ctx, "AB12C34"); err != nil || !ok || a.Email != "jane.doe@example.com" {
		t.Errorf("%+v %v %v", a, ok, err)
	}

	bad := users
	bad.Port = 1 // nothing listens there
	bad.Password = "s3cret-pw"
	if _, err := Open(ctx, bad, nil); err == nil || strings.Contains(err.Error(), "s3cret-pw") {
		t.Errorf("a failure to connect must not show the password: %v", err)
	}
	bad = users
	bad.Table = `T"x`
	if _, err := Open(ctx, bad, nil); err == nil {
		t.Error("a bad table name is refused at the start")
	}
}

// The error of a connection that cannot be made may quote the connection string, which holds the password percent-encoded.
func TestScrubHidesThePasswordInEveryFormItCanTake(t *testing.T) {
	for _, pw := range []string{"s3cret-pw", "p@ss:w/rd", "a b", "100%", "x+y&z=1", "ünï"} {
		raw := errors.New("cannot parse `postgres://app:" + url.UserPassword("x", pw).String()[2:] + "@host/db`; also " +
			pw + " and " + url.QueryEscape(pw) + " and " + url.PathEscape(pw))
		got := scrub(raw, pw)
		for _, form := range []string{pw, url.QueryEscape(pw), url.PathEscape(pw), url.UserPassword("x", pw).String()[2:]} {
			if strings.Contains(got.Error(), form) {
				t.Errorf("password %q: %q still shows as %q in %q", pw, form, form, got.Error())
			}
		}
		if !errors.Is(got, raw) || !strings.Contains(got.Error(), "host/db") {
			t.Errorf("the rest of the error stays: %v", got)
		}
	}
	plain := errors.New("no password here")
	if scrub(plain, "") != plain {
		t.Error("no password, no change")
	}
}

// ---- the people behind addresses ----

// emailSource is a source that can tell who is behind an address.
type emailSource struct {
	fakeSource
	byEmail map[string]string
	asked   [][]string
	failure error
}

func (f *emailSource) EEsByEmail(_ context.Context, emails []string) (map[string]string, error) {
	f.asked = append(f.asked, append([]string(nil), emails...))
	if f.failure != nil {
		return nil, f.failure
	}
	out := map[string]string{}
	for _, e := range emails {
		if ee, ok := f.byEmail[e]; ok {
			out[e] = ee
		}
	}
	return out, nil
}

func TestTheDirectoryAsksOnlyForTheAddressesItDoesNotKnow(t *testing.T) {
	src := &emailSource{byEmail: map[string]string{"jane@example.com": "AB12C34"}}
	d, now := newDir(src, time.Minute)
	ctx := context.Background()

	got, err := d.EEsByEmail(ctx, []string{" Jane@Example.com ", "nobody@example.com", "JANE@example.com", "", "  "})
	if err != nil || len(got) != 1 || got["jane@example.com"] != "AB12C34" {
		t.Fatalf("%v %v", got, err)
	}
	if len(src.asked) != 1 || len(src.asked[0]) != 2 {
		t.Errorf("each address once, in its normal form, empty ones not at all: %v", src.asked)
	}
	// a second page with one address more: only the new one is asked, and "nobody" is remembered too
	got, err = d.EEsByEmail(ctx, []string{"jane@example.com", "nobody@example.com", "bob@example.com"})
	if err != nil || len(got) != 1 || len(src.asked) != 2 || len(src.asked[1]) != 1 || src.asked[1][0] != "bob@example.com" {
		t.Errorf("%v %v asked=%v", got, err, src.asked)
	}
	// after the time to live everything is asked again, and a change is seen
	*now = now.Add(personTTL + time.Second)
	src.byEmail["bob@example.com"] = "CD56E78"
	got, err = d.EEsByEmail(ctx, []string{"jane@example.com", "bob@example.com"})
	if err != nil || got["bob@example.com"] != "CD56E78" || len(src.asked) != 3 || len(src.asked[2]) != 2 {
		t.Errorf("%v %v asked=%v", got, err, src.asked)
	}
}

func TestAFailureToAskForPeopleIsAnErrorAndIsNotRemembered(t *testing.T) {
	boom := errors.New("connection refused")
	src := &emailSource{byEmail: map[string]string{"jane@example.com": "AB12C34"}, failure: boom}
	d, _ := newDir(src, time.Minute)
	ctx := context.Background()
	for i := 1; i <= 2; i++ {
		if _, err := d.EEsByEmail(ctx, []string{"jane@example.com"}); !errors.Is(err, boom) || len(src.asked) != i {
			t.Fatalf("a failure is returned, not hidden, and asked again: %v %d", err, len(src.asked))
		}
	}
	src.failure = nil
	if got, err := d.EEsByEmail(ctx, []string{"jane@example.com"}); err != nil || got["jane@example.com"] != "AB12C34" {
		t.Errorf("%v %v", got, err)
	}
}

func TestASourceThatCannotTellWhoIsBehindAnAddressGivesNobody(t *testing.T) {
	d, _ := newDir(&fakeSource{}, time.Minute)
	if got, err := d.EEsByEmail(context.Background(), []string{"jane@example.com"}); err != nil || len(got) != 0 {
		t.Errorf("%v %v", got, err)
	}
}

func TestTheMemoryOfPeopleDoesNotGrowWithoutLimit(t *testing.T) {
	d, _ := newDir(&emailSource{byEmail: map[string]string{}}, time.Hour)
	for i := 0; i < maxCached+50; i += 25 {
		var batch []string
		for j := 0; j < 25; j++ {
			batch = append(batch, "p"+strconv.Itoa(i+j)+"@example.com")
		}
		_, _ = d.EEsByEmail(context.Background(), batch)
	}
	d.mu.Lock()
	n := len(d.people)
	d.mu.Unlock()
	if n > maxCached {
		t.Errorf("%d entries remembered, the limit is %d", n, maxCached)
	}
}

func TestThePeopleBehindAddressesAreFoundByTheirNewestRecord(t *testing.T) {
	conn, _ := scratchConn(t)
	r, err := NewReader(conn, usersSchema, "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	got, err := r.EEsByEmail(ctx, []string{
		"jane.doe@example.com", // the newest record of AB12C34
		"JANE.OLD@example.com", // an address that her newest record no longer has
		" pad@example.com ",    // stored with spaces
		"bob@example.com",      // his newest record is not active: the photo is still his
		"nobody@example.com",
		"",
		`x' OR '1'='1`, // data, never SQL
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"jane.doe@example.com": "AB12C34", "pad@example.com": "GH34I56", "bob@example.com": "cd56e78"}
	if len(got) != len(want) {
		t.Errorf("%v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if none, err := r.EEsByEmail(ctx, nil); err != nil || len(none) != 0 {
		t.Errorf("no addresses: %v %v", none, err)
	}

	// two people with one address: the newest record wins, and always the same one
	if _, err := conn.Exec(ctx, `INSERT INTO `+usersSchema+`."T_USER_ALL" ("HashID", "Email", "Name", "HashPassword", "Type", "UpdateDate", ee_code, activated)
		VALUES ('h7', 'Jane.Doe@example.com', 'Jane Two', 'x', 'user', '2026-07-01 08:00', 'JJ00J00', true)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if got, err := r.EEsByEmail(ctx, []string{"jane.doe@example.com"}); err != nil || got["jane.doe@example.com"] != "JJ00J00" {
			t.Errorf("%v %v", got, err)
		}
	}

	// a table that is not there is an error, not "nobody"
	r2, _ := NewReader(conn, "", "T_NOT_THERE")
	if _, err := r2.EEsByEmail(ctx, []string{"a@example.com"}); err == nil {
		t.Error("a missing table must be an error")
	}
}

func TestPeopleAreFoundByNameAddressOrCodeAmongActiveAccountsOnly(t *testing.T) {
	conn, _ := scratchConn(t)
	r, err := NewReader(conn, usersSchema, "T_USER_ALL")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	names := func(as []Account) string {
		var out []string
		for _, a := range as {
			out = append(out, a.EE+"/"+a.Name+"/"+a.Email)
		}
		return strings.Join(out, ",")
	}
	for text, want := range map[string]string{
		"jane":         "AB12C34/Jane Doe/jane.doe@example.com", // her newest record; the old address finds her too, as the newest
		"JANE.OLD":     "",                                      // an address that her newest record no longer has
		"ab12":         "AB12C34/Jane Doe/jane.doe@example.com", // by the code
		"bob":          "",                                      // his newest record is not active
		"PAD@":         "GH34I56/Pad Person/pad@example.com",    // stored with spaces
		"example":      "AB12C34/Jane Doe/jane.doe@example.com,GH34I56/Pad Person/pad@example.com",
		"e":            "", // one character finds nobody
		"%":            "", // nor does a pattern
		"__":           "", // the characters of LIKE are text
		`x' OR '1'='1`: "",
	} {
		got, err := r.FindPeople(ctx, text, 10)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if names(got) != want {
			t.Errorf("%q: %s, want %s", text, names(got), want)
		}
	}
	if got, _ := r.FindPeople(ctx, "example", 1); len(got) != 1 {
		t.Errorf("the limit: %d", len(got))
	}

	byMail, err := r.PeopleByEmail(ctx, []string{"Jane.Doe@example.com", "jane.old@example.com", "bob@example.com", "nobody@example.com", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(byMail) != 2 || byMail["jane.doe@example.com"].Name != "Jane Doe" || !byMail["jane.doe@example.com"].Activated ||
		byMail["bob@example.com"].EE != "cd56e78" || byMail["bob@example.com"].Activated {
		t.Errorf("by address: %+v", byMail)
	}
	d := NewDirectory(r, time.Minute)
	if got, err := d.FindPeople(ctx, "pad", 5); err != nil || names(got) != "GH34I56/Pad Person/pad@example.com" {
		t.Errorf("the directory: %v %v", names(got), err)
	}
	if got, err := NewDirectory(&fakeSource{}, time.Minute).PeopleByEmail(ctx, []string{"a@example.com"}); err != nil || len(got) != 0 {
		t.Errorf("a source that cannot tell: %v %v", got, err)
	}
}
