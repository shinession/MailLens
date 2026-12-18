package web

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// overviewDTO is the answer of /api/shares/overview as the page reads it.
type overviewDTO struct {
	Owner     bool            `json:"owner"`
	Mailboxes []ownedBoxDTO   `json:"mailboxes"`
	Shared    []sharedBoxDTO  `json:"shared_mailboxes"`
	People    []shareCountDTO `json:"people"`
	Mails     int64           `json:"mails"`
	WithMe    int64           `json:"with_me"`
}

func TestTheOwnerSharesAWholeMailboxAndTakesItBack(t *testing.T) {
	r := newRegEnv(t)
	olive, una, ben := r.session(eeOwner), r.session(eeUna), r.session(eeBen)
	readers := fmt.Sprintf("/api/mailbox/%d/readers", r.na)
	if keys(r.search(ben)) != "b2" || r.visible(ben) != 1 {
		t.Fatalf("Ben before: %s", keys(r.search(ben)))
	}

	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
	}{
		"nobody":                     {r.postJSON("", readers, `{"to":["ben@example.com"]}`), 401},
		"without the header":         {r.postJSON(olive, readers, `{"to":["ben@example.com"]}`, "X-Requested-With", ""), 403},
		"from another site":          {r.postJSON(olive, readers, `{"to":["ben@example.com"]}`, "Origin", "http://evil.example"), 403},
		"Ben owns nothing":           {r.postJSON(ben, readers, `{"to":["ben@example.com"]}`), 403},
		"Una shares Olive's mailbox": {r.postJSON(una, readers, `{"to":["ben@example.com"]}`), 403},
		"Olive shares Una's mailbox": {r.postJSON(olive, fmt.Sprintf("/api/mailbox/%d/readers", r.nb), `{"to":["ben@example.com"]}`), 403},
		"a mailbox that is not one":  {r.postJSON(olive, "/api/mailbox/0/readers", `{"to":["ben@example.com"]}`), 400},
		"nobody to share with":       {r.postJSON(olive, readers, `{"to":[]}`), 400},
		"everybody":                  {r.postJSON(olive, readers, `{"everyone":true}`), 400},
		"the key of everybody as to": {r.postJSON(olive, readers, `{"to":["*"]}`), 400},
		"not an address":             {r.postJSON(olive, readers, `{"to":["Ben"]}`), 400},
		"herself":                    {r.postJSON(olive, readers, `{"to":["OWNER@example.com"]}`), 400},
		"an address without account": {r.postJSON(olive, readers, `{"to":["nobody@example.com"]}`), 400},
		"an account switched off":    {r.postJSON(olive, readers, `{"to":["greg@example.com"]}`), 400},
		"no body":                    {r.postJSON(olive, readers, ``), 400},
	} {
		if c.rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, c.rec.Code, c.rec.Body.String(), c.code)
		}
	}
	if keys(r.search(ben)) != "b2" {
		t.Fatalf("a refused request shared something: Ben sees %s", keys(r.search(ben)))
	}

	// Olive shares her private mailbox with Ben: he sees all of it at once, as mail of a mailbox that is not his
	if rec := r.postJSON(olive, readers, `{"to":["Ben@Example.com"]}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"added":1`) {
		t.Fatalf("share A with Ben: %d %s", rec.Code, rec.Body.String())
	}
	hits := r.search(ben)
	if keys(hits) != "a1,a2,b2" || r.visible(ben) != 3 {
		t.Fatalf("Ben sees %s (%d)", keys(hits), r.visible(ben))
	}
	for _, e := range []string{"a1", "a2"} {
		if h := hits[e]; h.Unread || h.Shareable || h.Shared || h.Mailbox != "Box A" || h.SharedBy != "" {
			t.Errorf("%s for Ben: %+v", e, h)
		}
	}
	var msg messageDTO
	decode(t, r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["a1"]), ben), &msg)
	if msg.Subject != "Olive and Una" || msg.Shareable || msg.Unread || msg.OpenOutlook || msg.Mailbox != "Box A" {
		t.Errorf("a1 opened by Ben: %+v", msg)
	}
	if rec := r.get(fmt.Sprintf("%s/attachment/%d/1", base, r.ids["a1"]), ben); rec.Code != 200 || rec.Body.String() != "%PDF of A" {
		t.Errorf("the attachment of a1 for Ben: %d", rec.Code)
	}
	// he reads, he does not own: no share of the mail, no change of the mailbox
	if rec := r.postJSON(ben, "/api/shares", fmt.Sprintf(`{"ids":[%d],"to":["una@example.com"]}`, r.ids["a1"])); rec.Code != 403 {
		t.Errorf("Ben shares a1 on: %d", rec.Code)
	}
	if rec := r.postJSON(ben, readers+"/remove", `{"all":true}`); rec.Code != 403 {
		t.Errorf("Ben takes A back from everybody: %d", rec.Code)
	}
	if rec := r.setMode(ben, r.na, `{"mode":"shared"}`); rec.Code != 403 {
		t.Errorf("Ben changes the mode of A: %d", rec.Code)
	}
	// Una, whose mailbox A is not shared with, still sees only what she is part of there (nothing: A is private)
	if _, ok := r.search(una)["a1"]; ok {
		t.Error("Una sees a1 of the private mailbox A")
	}

	// what the page of the shares says to each of them
	var ov overviewDTO
	decode(t, r.get(base+"/api/shares/overview", olive), &ov)
	if !ov.Owner || len(ov.Mailboxes) != 1 || ov.Mailboxes[0].Number != r.na || ov.Mailboxes[0].Mode != "private" ||
		len(ov.Mailboxes[0].Readers) != 1 || ov.Mailboxes[0].Readers[0].Email != "ben@example.com" || ov.Mailboxes[0].Readers[0].Name != "Ben Person" ||
		ov.Mailboxes[0].Readers[0].At == "" || len(ov.Shared) != 0 {
		t.Errorf("the overview of Olive: %+v", ov)
	}
	ov = overviewDTO{}
	decode(t, r.get(base+"/api/shares/overview", ben), &ov)
	if ov.Owner || len(ov.Mailboxes) != 0 || len(ov.Shared) != 1 || ov.Shared[0].Number != r.na || ov.Shared[0].Name != "Box A" ||
		ov.Shared[0].Owner != "Olive Owner" || ov.Shared[0].At == "" || ov.People != nil {
		t.Errorf("the overview of Ben: %+v", ov)
	}

	// taken back: at once
	for name, c := range map[string]struct {
		body string
		code int
	}{
		"nobody and not all": {`{}`, 400},
		"all and somebody":   {`{"all":true,"to":["ben@example.com"]}`, 400},
		"everybody":          {`{"everyone":true}`, 400},
	} {
		if rec := r.postJSON(olive, readers+"/remove", c.body); rec.Code != c.code {
			t.Errorf("take back, %s: %d", name, rec.Code)
		}
	}
	if rec := r.postJSON(olive, readers+"/remove", `{"to":["BEN@example.com"]}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Fatalf("take A back from Ben: %d %s", rec.Code, rec.Body.String())
	}
	if keys(r.search(ben)) != "b2" || r.visible(ben) != 1 {
		t.Errorf("Ben sees %s after A was taken back", keys(r.search(ben)))
	}
	if rec := r.get(fmt.Sprintf("%s/api/message/%d", base, r.ids["a1"]), ben); rec.Code != 404 {
		t.Errorf("a1 opened by Ben after A was taken back: %d", rec.Code)
	}
	// all at once
	if rec := r.postJSON(olive, readers, `{"to":["ben@example.com","una@example.com"]}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"added":2`) {
		t.Fatalf("share A with two: %d %s", rec.Code, rec.Body.String())
	}
	if rec := r.postJSON(olive, readers+"/remove", `{"all":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":2`) {
		t.Errorf("take A back from all: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(r.log.String(), "ben@example.com") || strings.Contains(r.log.String(), "una@example.com") {
		t.Errorf("the log names an address:\n%s", r.log.String())
	}
}

func TestThePageOfTheSharesListsWhatIsSharedAndTakesItBack(t *testing.T) {
	r := newRegEnv(t)
	olive, una, ben := r.session(eeOwner), r.session(eeUna), r.session(eeBen)
	a1, a2 := r.ids["a1"], r.ids["a2"]
	for _, body := range []string{fmt.Sprintf(`{"ids":[%d],"to":["una@example.com"]}`, a1), fmt.Sprintf(`{"ids":[%d],"everyone":true}`, a2)} {
		if rec := r.postJSON(olive, "/api/shares", body); rec.Code != 200 {
			t.Fatalf("share %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	type list struct {
		Mails  []sharedMailDTO `json:"mails"`
		Total  int64           `json:"total"`
		Offset int             `json:"offset"`
		Limit  int             `json:"limit"`
	}
	ids := func(l list) string {
		var out []string
		for _, m := range l.Mails {
			for e, id := range r.ids {
				if id == m.ID {
					out = append(out, e)
				}
			}
		}
		return strings.Join(out, " ")
	}
	for query, want := range map[string]string{
		"":                       "a2 a1",
		"?key=una@example.com":   "a1",
		"?key=%2A":               "a2",
		"?q=alone":               "a2",
		"?limit=1":               "a2",
		"?limit=1&offset=1":      "a1",
		"?offset=2":              "",
		"?key=ben@example.com":   "",
		"?q=una&key=%2A":         "",
		"?q=%25":                 "",
		"?key=UNA%40Example.com": "a1",
	} {
		var l list
		decode(t, r.get(base+"/api/shares"+query, olive), &l)
		if got := ids(l); got != want {
			t.Errorf("%q: %q, want %q (%+v)", query, got, want, l)
		}
	}
	var l list
	decode(t, r.get(base+"/api/shares?limit=1", olive), &l)
	if l.Total != 2 || l.Limit != 1 || l.Offset != 0 {
		t.Errorf("the part: %+v", l)
	}
	for _, bad := range []string{"?limit=0", "?limit=101", "?offset=-1", "?offset=10001", "?limit=x", "?key=nobody", "?q=" + strings.Repeat("x", 301)} {
		if rec := r.get(base+"/api/shares"+bad, olive); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	if rec := r.get(base+"/api/shares", ben); rec.Code != 403 {
		t.Errorf("Ben lists shares: %d", rec.Code)
	}

	var ov overviewDTO
	decode(t, r.get(base+"/api/shares/overview", olive), &ov)
	if ov.Mails != 2 || len(ov.People) != 2 || !ov.People[0].Everyone || ov.People[0].Mails != 1 || ov.People[1].Email != "una@example.com" ||
		ov.People[1].Name != "Una Person" || ov.People[1].Mails != 1 {
		t.Errorf("the people of Olive's shares: %+v", ov)
	}

	// what the others see as shared with them: Una a1 (by name) and a2 (everybody), Ben a2 only
	type withMeList struct {
		Mails []withMeMailDTO `json:"mails"`
		Total int64           `json:"total"`
	}
	var wm withMeList
	decode(t, r.get(base+"/api/shares/with-me", una), &wm)
	if wm.Total != 2 || len(wm.Mails) != 2 || wm.Mails[0].ID != a2 || !wm.Mails[0].Everyone || wm.Mails[1].ID != a1 || wm.Mails[1].Everyone ||
		wm.Mails[1].SharedBy != "Olive Owner" || wm.Mails[1].SharedAt == "" {
		t.Errorf("shared with Una: %+v", wm)
	}
	wm = withMeList{}
	decode(t, r.get(base+"/api/shares/with-me?q=alone", ben), &wm)
	if wm.Total != 1 || len(wm.Mails) != 1 || wm.Mails[0].ID != a2 {
		t.Errorf("shared with Ben: %+v", wm)
	}
	ov = overviewDTO{}
	decode(t, r.get(base+"/api/shares/overview", una), &ov)
	if ov.WithMe != 2 {
		t.Errorf("Una's count of what is shared with her: %+v", ov)
	}
	if rec := r.get(base+"/api/shares/with-me", olive); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Errorf("shared with Olive: %d %s", rec.Code, rec.Body.String())
	}

	// everything of a person at once
	for name, c := range map[string]struct {
		sid, body string
		code      int
	}{
		"nobody named":      {olive, `{}`, 400},
		"not an address":    {olive, `{"to":["una"]}`, 400},
		"Ben owns nothing":  {ben, `{"to":["una@example.com"]}`, 403},
		"without a session": {"", `{"to":["una@example.com"]}`, 401},
	} {
		if rec := r.postJSON(c.sid, "/api/shares/remove-all", c.body); rec.Code != c.code {
			t.Errorf("remove all, %s: %d", name, rec.Code)
		}
	}
	if rec := r.postJSON(olive, "/api/shares/remove-all", `{"to":["UNA@example.com"]}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Errorf("take everything back from Una: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := r.search(una)["a1"]; ok {
		t.Error("Una still sees a1")
	}
	if rec := r.postJSON(olive, "/api/shares/remove-all", `{"everyone":true}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Errorf("take everything back from everybody: %d %s", rec.Code, rec.Body.String())
	}
	if keys(r.search(ben)) != "b2" {
		t.Errorf("Ben sees %s", keys(r.search(ben)))
	}
	if strings.Contains(r.log.String(), "una@example.com") {
		t.Errorf("the log names an address:\n%s", r.log.String())
	}
}

func TestThePageOfTheShares(t *testing.T) {
	r := newRegEnv(t)
	olive, ben := r.session(eeOwner), r.session(eeBen)
	page := r.pageOf(base+"/shares", olive)
	for _, want := range []string{`/static/shares.js?v=9.9.9`, `/static/shares.css?v=9.9.9`, `id="sec-boxes"`, `id="sec-mails"`, `id="sec-withme"`, `id="readers-dialog"`, `data-owner="1"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of the shares for Olive lacks %s", want)
		}
	}
	page = r.pageOf(base+"/shares", ben)
	if !strings.Contains(page, `id="sec-withme"`) || strings.Contains(page, `id="sec-boxes"`) || strings.Contains(page, `id="readers-dialog"`) {
		t.Error("the page of the shares for Ben shows the parts of an owner")
	}
	if m := inlineScript.FindAllStringSubmatch(page, -1); len(m) > 0 {
		for _, s := range m {
			if !strings.Contains(s[1], "src=") && !strings.Contains(s[1], `type="application/json"`) {
				t.Errorf("an inline script: %s", s[0])
			}
		}
	}
	// the search page links to it: for an owner "My shares", for anybody else "Shared with me"
	if p := r.pageOf(base+"/", olive, "Cookie", "maillens_lang=en; maillens_session="+olive); !strings.Contains(p, `href="`+base+`/shares">My shares`) {
		t.Error("the search page of Olive has no link to her shares")
	}
	if p := r.pageOf(base+"/", ben, "Cookie", "maillens_lang=en; maillens_session="+ben); !strings.Contains(p, `href="`+base+`/shares">Shared with me`) {
		t.Error("the search page of Ben has no link to what is shared with him")
	}
	if rec := r.get(base+"/shares", ""); rec.Code != 303 || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("the page of the shares without a session: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestThePageOfOneMailboxHasNoShares(t *testing.T) {
	e := newEnv(t, inbox())
	owner := e.session(eeOwner)
	if rec := e.get(base+"/shares", owner); rec.Code != 303 || rec.Header().Get("Location") != base+"/" {
		t.Errorf("the page of the shares of one mailbox: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	for _, path := range []string{"/api/shares/overview", "/api/shares/with-me"} {
		if rec := e.get(base+path, owner); rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if p := e.pageOf(base+"/", owner); strings.Contains(p, base+"/shares") {
		t.Error("the search page of one mailbox links to the shares")
	}
}
