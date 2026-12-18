package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"maillens/internal/accounts"
	"maillens/internal/auth"
)

// fakeFinder finds the people of the fake account table, as accounts.Reader does: active accounts with an address whose
// name, address or code holds the text.
type fakeFinder struct{ users *fakeUsers }

func (f *fakeFinder) FindPeople(_ context.Context, text string, limit int) ([]accounts.Account, error) {
	f.users.mu.Lock()
	defer f.users.mu.Unlock()
	text = strings.ToLower(strings.TrimSpace(text))
	var out []accounts.Account
	if len([]rune(text)) < 2 {
		return nil, nil
	}
	for _, a := range f.users.m {
		email := accounts.NormalizeEmail(a.Email)
		if a.Activated && strings.Contains(email, "@") && (strings.Contains(strings.ToLower(a.Name), text) || strings.Contains(email, text) || strings.Contains(strings.ToLower(a.EE), text)) {
			a.Email = email
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b accounts.Account) int { return strings.Compare(a.Name, b.Name) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeFinder) PeopleByEmail(_ context.Context, emails []string) (map[string]accounts.Account, error) {
	f.users.mu.Lock()
	defer f.users.mu.Unlock()
	out := map[string]accounts.Account{}
	for _, e := range emails {
		for _, a := range f.users.m {
			if accounts.SameEmail(a.Email, e) {
				out[accounts.NormalizeEmail(e)] = a
			}
		}
	}
	return out, nil
}

// postJSON sends a change from the script of the page ("" for nobody); hdr can take a header away (an empty value) or add one.
func (r *regEnv) postJSON(sid, path, body string, hdr ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
	req.Host = "mail.example.com"
	req.Header.Set("X-Requested-With", auth.RequestedWith)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			req.Header.Del(hdr[i])
		} else {
			req.Header.Set(hdr[i], hdr[i+1])
		}
	}
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: "maillens_session", Value: sid})
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func (r *regEnv) visible(sid string) int64 {
	r.t.Helper()
	var st personStatusDTO
	decode(r.t, r.get(base+"/api/status", sid), &st)
	return st.Visible
}

func TestTheOwnerSharesSingleMailsWithNamedPeopleOrEverybody(t *testing.T) {
	r := newRegEnv(t)
	olive, una, nina, ben := r.session(eeOwner), r.session(eeUna), r.session(eeNoMel), r.session(eeBen)
	a1, a2, b2 := r.ids["a1"], r.ids["a2"], r.ids["b2"]

	// what Olive may share is marked; nothing of somebody else's mailbox is
	hits := r.search(olive)
	if !hits["a1"].Shareable || !hits["a2"].Shareable || hits["b1"].Shareable || hits["a2"].Shared {
		t.Errorf("Olive's results: %+v", hits)
	}
	if keys(r.search(ben)) != "b2" || r.visible(ben) != 1 {
		t.Fatalf("Ben before: %s", keys(r.search(ben)))
	}

	share := fmt.Sprintf(`{"ids":[%d],"to":["Ben@Example.com"]}`, a2)
	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
	}{
		"nobody":                      {r.postJSON("", "/api/shares", share), 401},
		"without the header":          {r.postJSON(olive, "/api/shares", share, "X-Requested-With", ""), 403},
		"from another site":           {r.postJSON(olive, "/api/shares", share, "Origin", "http://evil.example"), 403},
		"Ben owns nothing":            {r.postJSON(ben, "/api/shares", share), 403},
		"Una shares Olive's mail":     {r.postJSON(una, "/api/shares", fmt.Sprintf(`{"ids":[%d,%d],"to":["ben@example.com"]}`, b2, a2)), 403},
		"no messages":                 {r.postJSON(olive, "/api/shares", `{"ids":[],"to":["ben@example.com"]}`), 400},
		"nobody to share with":        {r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d]}`, a2)), 400},
		"not an address":              {r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["Ben"]}`, a2)), 400},
		"the key of everybody as to":  {r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["*"]}`, a2)), 400},
		"an address without account":  {r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["nobody@example.com"]}`, a2)), 400},
		"an account that is switched": {r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["greg@example.com"]}`, a2)), 400},
		"a negative id":               {r.postJSON(olive, "/api/shares", `{"ids":[-1],"to":["ben@example.com"]}`), 400},
		"no body":                     {r.postJSON(olive, "/api/shares", ``), 400},
	} {
		if c.rec.Code != c.code {
			t.Errorf("%s: %d %s", name, c.rec.Code, c.rec.Body)
		}
	}
	// the key of everybody is not an address: "to" is refused as it stands, before any account is looked up
	if rec := r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["*"]}`, a2)); !strings.Contains(rec.Body.String(), `"code":"bad_request"`) {
		t.Errorf("the key of everybody as an address: %s", rec.Body)
	}
	if rec := r.get(base+"/api/people?q="+strings.Repeat("x", maxFieldChars+1), olive); rec.Code != 400 {
		t.Errorf("a text too long to look for: %d", rec.Code)
	}
	rec := r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["nobody@example.com","ben@example.com"]}`, a2))
	if !strings.Contains(rec.Body.String(), `"unknown":["nobody@example.com"]`) || !strings.Contains(rec.Body.String(), "unknown_people") {
		t.Errorf("the unknown address is named: %s", rec.Body)
	}
	if keys(r.search(ben)) != "b2" {
		t.Fatalf("a refused share showed Ben %s", keys(r.search(ben)))
	}

	// shared with Ben: he sees a2, says who shared it, and nothing that is Olive's alone
	if rec := r.postJSON(olive, "/api/shares", share); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"messages":1`) {
		t.Fatalf("share: %d %s", rec.Code, rec.Body)
	}
	hits = r.search(ben)
	if keys(hits) != "a2,b2" || hits["a2"].SharedBy != "Olive Owner" || hits["a2"].Unread || hits["a2"].Shareable || hits["a2"].Mailbox != "" {
		t.Errorf("Ben after the share: %s %+v", keys(hits), hits["a2"])
	}
	if hits["b2"].SharedBy != "" || hits["b2"].Shared { // the mail he is part of is not shared with him
		t.Errorf("b2 for Ben: %+v", hits["b2"])
	}
	var mb messageDTO
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, b2), ben), &mb)
	if mb.SharedBy != "" || mb.Shareable || len(mb.Shares) != 0 {
		t.Errorf("b2 opened by Ben: %+v", mb)
	}
	if r.visible(ben) != 2 { // the count of the status is not served stale from its cache
		t.Errorf("Ben's count after the share: %d", r.visible(ben))
	}
	var m messageDTO
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, a2), ben), &m)
	if m.SharedBy != "Olive Owner" || m.Shareable || len(m.Shares) != 0 || m.Unread {
		t.Errorf("a2 for Ben: %+v", m)
	}
	if keys(r.search(una)) != "b1,b2" {
		t.Errorf("Una sees %s", keys(r.search(una)))
	}
	// Olive sees that a2 is shared, and with whom
	if h := r.search(olive)["a2"]; !h.Shared {
		t.Errorf("a2 for Olive: %+v", h)
	}
	m = messageDTO{}
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, a2), olive), &m)
	if !m.Shareable || m.SharedBy != "" || len(m.Shares) != 1 || m.Shares[0].Email != "ben@example.com" || m.Shares[0].Name != "Ben Person" || m.Shares[0].EE != eeBen {
		t.Errorf("a2 for Olive: %+v", m)
	}

	// with everybody: Nina, whose account has no address, sees a1 and may download its attachment
	if rec := r.postJSON(olive, "/api/shares", fmt.Sprintf(`{"ids":[%d],"everyone":true}`, a1)); rec.Code != 200 {
		t.Fatalf("share with everybody: %d %s", rec.Code, rec.Body)
	}
	if keys(r.search(nina)) != "a1" {
		t.Fatalf("Nina sees %s", keys(r.search(nina)))
	}
	m = messageDTO{}
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, a1), nina), &m)
	if len(m.AttachmentFiles) != 1 || m.AttachmentFiles[0].URL == "" {
		t.Fatalf("a1 for Nina: %+v", m.AttachmentFiles)
	}
	if rec := r.get(m.AttachmentFiles[0].URL, nina); rec.Code != 200 || rec.Body.String() != "%PDF of A" {
		t.Errorf("the attachment of a1 for Nina: %d %q", rec.Code, rec.Body)
	}
	if !strings.Contains(r.get(base+"/", nina).Body.String(), "shared with everybody") {
		t.Error("the page tells Nina, who has no address, that she sees what is shared with everybody")
	}

	// the list of Olive's shares, the people she may share with: for owners only
	var list struct {
		Mails []sharedMailDTO `json:"mails"`
	}
	decode(t, r.get(base+"/api/shares", olive), &list)
	if len(list.Mails) != 2 || list.Mails[0].ID != a1 || !list.Mails[0].Shares[0].Everyone || list.Mails[1].ID != a2 || list.Mails[1].Shares[0].Name != "Ben Person" {
		t.Errorf("Olive's shares: %+v", list)
	}
	if rec := r.get(base+"/api/shares", ben); rec.Code != 403 {
		t.Errorf("Ben's shares: %d", rec.Code)
	}
	var found []personFoundDTO
	decode(t, r.get(base+"/api/people?q=BEN", olive), &found)
	if len(found) != 1 || found[0].Email != "ben@example.com" || found[0].Name != "Ben Person" {
		t.Errorf("people for BEN: %+v", found)
	}
	found = nil
	decode(t, r.get(base+"/api/people?q=example", olive), &found) // Olive herself is not offered
	for _, p := range found {
		if p.Email == "owner@example.com" {
			t.Errorf("Olive is offered herself: %+v", found)
		}
	}
	if len(found) != 2 {
		t.Errorf("people for example: %+v", found)
	}
	found = nil
	decode(t, r.get(base+"/api/people?q=gr", olive), &found)
	if len(found) != 0 {
		t.Errorf("a switched-off account is offered: %+v", found)
	}
	if rec := r.get(base+"/api/people?q=ben", ben); rec.Code != 403 {
		t.Errorf("Ben looks for people: %d", rec.Code)
	}

	// taking back: Una cannot, Olive can, and Ben no longer sees a2
	take := fmt.Sprintf(`{"ids":[%d],"to":["ben@example.com"]}`, a2)
	if rec := r.postJSON(una, "/api/shares/remove", take); rec.Code != 403 {
		t.Errorf("Una takes back: %d", rec.Code)
	}
	if rec := r.postJSON(olive, "/api/shares/remove", take, "X-Requested-With", ""); rec.Code != 403 {
		t.Errorf("without the header: %d", rec.Code)
	}
	if rec := r.postJSON(olive, "/api/shares/remove", take); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Errorf("Olive takes back: %d %s", rec.Code, rec.Body)
	}
	if keys(r.search(ben)) != "a1,b2" || r.visible(ben) != 2 { // a1 is still shared with everybody
		t.Errorf("Ben after: %s", keys(r.search(ben)))
	}
	if rec := r.get(fmt.Sprintf("%s/api/message/%d", base, a2), ben); rec.Code != 404 {
		t.Errorf("a2 for Ben after: %d", rec.Code)
	}
	if rec := r.postJSON(olive, "/api/shares/remove", fmt.Sprintf(`{"ids":[%d]}`, a1)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Errorf("Olive takes everything back from a1: %d %s", rec.Code, rec.Body)
	}
	if keys(r.search(nina)) != "" || keys(r.search(ben)) != "b2" || r.visible(ben) != 1 {
		t.Errorf("after: Nina %s, Ben %s", keys(r.search(nina)), keys(r.search(ben)))
	}

	logs := r.log.String()
	if !strings.Contains(logs, "mail was shared on the page") || !strings.Contains(logs, "shares were taken back") || strings.Contains(logs, "example.com") || strings.Contains(logs, "Olive and Una") {
		t.Errorf("the log: %s", logs)
	}
}

func TestOnlyAnOwnerGetsTheControlsOfShares(t *testing.T) {
	r := newRegEnv(t)
	if page := r.get(base+"/", r.session(eeOwner)).Body.String(); !strings.Contains(page, `id="select-bar"`) || !strings.Contains(page, `id="share-dialog"`) {
		t.Error("Olive's page has no controls of shares")
	}
	if page := r.get(base+"/", r.session(eeBen)).Body.String(); strings.Contains(page, `id="select-bar"`) || strings.Contains(page, `id="share-dialog"`) {
		t.Error("Ben's page has controls of shares")
	}
	// the owner of a mailbox whose index cannot hold shares yet (its maillens is older) gets none either
	conn, err := pgx.Connect(context.Background(), os.Getenv("MAILLENS_TEST_PG"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), `DROP TABLE maillens_web_b.share; DELETE FROM maillens_web_b.schema_version WHERE version >= 6`); err != nil {
		t.Fatal(err)
	}
	r.multi.Refresh()
	if page := r.get(base+"/", r.session(eeUna)).Body.String(); strings.Contains(page, `id="select-bar"`) {
		t.Error("Una's page has controls of shares, though her index cannot hold them")
	}
	if h := r.search(r.session(eeUna)); h["b2"].Shareable {
		t.Errorf("b2 of an index without shares can be selected: %+v", h["b2"])
	}
	if rec := r.postJSON(r.session(eeUna), "/api/shares", fmt.Sprintf(`{"ids":[%d],"everyone":true}`, r.ids["b2"])); rec.Code != 409 || !strings.Contains(rec.Body.String(), "shares_unavailable") {
		t.Errorf("a share in an index without shares: %d %s", rec.Code, rec.Body)
	}
	// a page of one mailbox has no shares
	e := newEnv(t, &fakeReader{})
	req := httptest.NewRequest(http.MethodPost, base+"/api/shares", strings.NewReader(`{"ids":[1],"everyone":true}`))
	req.Host = "mail.example.com"
	req.Header.Set("X-Requested-With", auth.RequestedWith)
	req.AddCookie(&http.Cookie{Name: "maillens_session", Value: e.session(eeOwner)})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("a page of one mailbox: %d %s", rec.Code, rec.Body)
	}
	if page := e.get(base+"/", e.session(eeOwner)).Body.String(); strings.Contains(page, `id="select-bar"`) {
		t.Error("a page of one mailbox has controls of shares")
	}
}
