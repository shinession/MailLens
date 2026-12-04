package web

import (
	"strings"
	"testing"

	"maillens/internal/accounts"
	"maillens/internal/model"
)

// What a person is in a message (the sender, in To, in Cc, in Bcc) is looked for with the address of their account, and the
// hit says it.

func aHit(role string) model.SearchResult {
	return model.SearchResult{Hits: []model.Hit{{ID: 7, Subject: "Invoice", SenderName: "Jane", SenderEmail: "jane@example.com", Role: role}}}
}

func TestTheSearchAsksWhatThePersonIsWithTheAddressOfTheirAccount(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	// the owner's address is stored with spaces and capitals; the comparison is made with the normal form
	e.get(base+"/api/search?q=hello", e.session(eeOwner))
	e.get(base+"/api/search?q=hello", e.session(eeUna))
	if len(r.searchCalls) != 2 {
		t.Fatalf("calls: %d", len(r.searchCalls))
	}
	if me := r.searchCalls[0].Me; len(me) != 1 || me[0] != "owner@example.com" {
		t.Errorf("the owner: %v", me)
	}
	if me := r.searchCalls[1].Me; len(me) != 1 || me[0] != "una@example.com" {
		t.Errorf("a person: %v", me)
	}
	if sc := r.searchCalls[1].Scope; sc.All || len(sc.Addrs) != 1 || sc.Addrs[0] != "una@example.com" {
		t.Errorf("and the scope is what it was: %+v", sc)
	}
}

func TestWithoutAnAddressNothingIsAskedAndNothingIsSaid(t *testing.T) {
	// the page without a sign-in: the person is the owner and has no account
	r := &fakeReader{searchRes: aHit("")}
	get(t, newLocal(t, r), local, "/api/search?q=hello")
	if me := r.searchCalls[0].Me; len(me) != 0 {
		t.Errorf("without a sign-in nobody's address is known: %v", me)
	}
	// an account with a placeholder instead of an address is not looked at at all
	for _, placeholder := range []string{"-", "n/a", ""} {
		r := inbox()
		e := newEnv(t, r)
		e.users.set(eeUna, func(a *accounts.Account) { a.Email = placeholder })
		e.get(base+"/api/search?q=hello", e.session(eeUna))
		if len(r.searchCalls) != 0 {
			t.Errorf("%q: somebody without an address gets no search", placeholder)
		}
	}
}

func TestTheRoleOfAHitReachesThePage(t *testing.T) {
	for _, role := range []string{model.RoleSender, model.RoleTo, model.RoleCc, model.RoleBcc, model.RoleNamed} {
		r := &fakeReader{searchRes: aHit(role)}
		rec := get(t, newLocal(t, r), local, "/api/search?q=invoice")
		var out searchResponse
		decode(t, rec, &out)
		if len(out.Hits) != 1 || out.Hits[0].Role != role {
			t.Errorf("%s: %s", role, rec.Body)
		}
	}
	// no role, no word of it
	rec := get(t, newLocal(t, &fakeReader{searchRes: aHit("")}), local, "/api/search?q=invoice")
	if strings.Contains(rec.Body.String(), `"role"`) {
		t.Errorf("a hit without a role does not mention one: %s", rec.Body)
	}
}

// A result without a mark has an empty place for it, and the place only exists on a page where other results have marks: on a
// page where none has (nobody is signed in, or the person has no address) the empty cell would take a place in the grid of
// two columns and push the sender and the text out of them (seen in a browser, in 0.2.0: it was there since 0.1.8).
func TestTheEmptyPlaceOfAMarkOnlyExistsWhereTheOtherResultsHaveMarks(t *testing.T) {
	b, err := embedded.ReadFile("static/search.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	hidden := strings.Index(css, ".ml-result .ml-role-gap { display: none; }")
	shown := strings.Index(css, ".ml-results.has-roles .ml-result .ml-role-gap { display: block; }")
	if hidden < 0 || shown < 0 || hidden > shown {
		t.Errorf("the empty place is hidden, and shown again where the results have marks (in that order): %d %d", hidden, shown)
	}
}

// The viewer of a message makes room for itself: the search and the list move to the left while it is open (search.css, on a
// window that is wide enough for both) and back when it closes (search.js). The look of it was checked in a browser; this keeps
// the three parts together.
func TestTheViewerMakesRoomForItselfOnAWideWindow(t *testing.T) {
	read := func(name string) string {
		b, err := embedded.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	page, css, js := read("templates/search.html"), read("static/search.css"), read("static/search.js")
	if !strings.Contains(page, `<div class="ml-stage" id="stage">`) || strings.Index(page, `class="ml-stage"`) > strings.Index(page, `<main class="ml-page`) ||
		strings.Index(page, `</main>`) > strings.Index(page, `id="viewer"`) {
		t.Error("the page and its list are inside the stage that makes room, the viewer is outside of it")
	}
	rule := strings.Index(css, "body.has-viewer .ml-stage")
	media := strings.LastIndex(css[:max(rule, 0)], "@media")
	if rule < 0 || media < 0 || !strings.Contains(css[media:rule], "min-width: 1600px") || !strings.Contains(css[rule:rule+80], "padding-right: 820px") {
		t.Error("the stage gets room for the viewer (820px) on a window of at least 1600px")
	}
	if !strings.Contains(css, ".ml-stage { transition: padding-right") {
		t.Error("the move is animated")
	}
	if !strings.Contains(js, "document.body.classList.add('has-viewer')") || !strings.Contains(js, "document.body.classList.remove('has-viewer')") {
		t.Error("the script says when the viewer is open")
	}
	if strings.Count(css, "width: min(820px, 100%)") != 1 {
		t.Error("the room that is made is the width of the viewer; change both together")
	}
}
