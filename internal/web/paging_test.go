package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"maillens/internal/model"
)

// pageOf makes the hits of a page of n messages.
func pageOf(n int) []model.Hit {
	out := make([]model.Hit, n)
	for i := range out {
		out[i] = model.Hit{ID: int64(i + 1), Subject: "Invoice " + strconv.Itoa(i+1), SenderName: "Jane", SenderEmail: "jane@example.com"}
	}
	return out
}

// The figures of a response are the store's count where the page does not say otherwise. Where the two disagree the page that
// was served is right: they come from different statements, and a sync may add mail in between.
func TestThePagesAreCountedFromTheTotalAndCorrectedByThePage(t *testing.T) {
	cases := []struct {
		name              string
		total             int64
		page, size, shown int
		more              bool
		wantTotal         int64
		wantPages         int
	}{
		{"nothing found", 0, 1, 25, 0, false, 0, 0},
		{"a page that is not full", 10, 1, 25, 10, false, 10, 1},
		{"exactly one page", 25, 1, 25, 25, false, 25, 1},
		{"exactly two pages", 50, 2, 25, 25, false, 50, 2},
		{"one message on the last page", 51, 3, 25, 1, false, 51, 3},
		{"the first of many", 130, 1, 25, 25, true, 130, 6},
		{"a page of size one", 7, 3, 1, 1, true, 7, 7},

		// a page beyond the end has no results; it still says how many pages there are, for the browser to go to the last one
		{"a page beyond the end", 130, 9, 25, 0, false, 130, 6},
		{"a page beyond the end of nothing", 0, 5, 25, 0, false, 0, 0},

		// the page is the truth
		{"a store that does not count", 0, 2, 25, 25, true, 51, 3},
		{"a count that is too small for the page", 30, 3, 25, 10, false, 60, 3},
		{"a count that says the end while more follows", 50, 2, 25, 25, true, 51, 3},
	}
	for _, c := range cases {
		total, pages := pagesOf(c.total, c.page, c.size, c.shown, c.more)
		if total != c.wantTotal || pages != c.wantPages {
			t.Errorf("%s: total %d pages %d, want %d and %d", c.name, total, pages, c.wantTotal, c.wantPages)
		}
	}
}

func TestSearchSaysHowManyMessagesAndPagesThereAre(t *testing.T) {
	search := func(r *fakeReader, target string) searchResponse {
		t.Helper()
		rec := get(t, newLocal(t, r), local, target)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", target, rec.Code, rec.Body)
		}
		var out searchResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// 130 messages at 25 to a page are six pages; the first has a next page, the last has none
	first := search(&fakeReader{searchRes: model.SearchResult{Hits: pageOf(25), HasMore: true, Total: 130}}, "/api/search?q=invoice")
	if first.Total != 130 || first.Pages != 6 || first.Page != 1 || !first.HasMore || len(first.Hits) != 25 {
		t.Errorf("first page: %+v", first)
	}
	last := search(&fakeReader{searchRes: model.SearchResult{Hits: pageOf(5), Total: 130}}, "/api/search?q=invoice&page=6")
	if last.Total != 130 || last.Pages != 6 || last.Page != 6 || last.HasMore {
		t.Errorf("last page: %+v", last)
	}
	// a page beyond the end says where the end is
	beyond := search(&fakeReader{searchRes: model.SearchResult{Total: 130}}, "/api/search?q=invoice&page=9")
	if len(beyond.Hits) != 0 || beyond.Page != 9 || beyond.Total != 130 || beyond.Pages != 6 {
		t.Errorf("beyond the end: %+v", beyond)
	}
	// nothing found: no pages (and the JSON has the fields, for the script that reads them)
	rec := get(t, newLocal(t, &fakeReader{}), local, "/api/search?q=nothing")
	for _, want := range []string{`"total":0`, `"pages":0`, `"hits":[]`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("an empty answer has %s: %s", want, rec.Body)
		}
	}
	// a search by relevance that ranked the newest matches only has the pages of those
	capped := search(&fakeReader{searchRes: model.SearchResult{Hits: pageOf(25), HasMore: true, Total: 5000, Truncated: true}}, "/api/search?q=invoice")
	if capped.Total != 5000 || capped.Pages != 200 || !capped.Truncated {
		t.Errorf("ranked: %+v", capped)
	}
	// a person whose account has no address finds nothing and has no pages
	if got := search(&fakeReader{}, "/api/search"); got.Total != 0 || got.Pages != 0 {
		t.Errorf("no query: %+v", got)
	}
}

// The page number of the address may reach the last page of any index this program is for; the one beyond that is refused
// (TestSearchRejectsBadInput), and what asks for it never reaches the database.
func TestThePageLimitIsOutOfTheWayOfTheLastPage(t *testing.T) {
	r := &fakeReader{}
	rec := get(t, newLocal(t, r), local, "/api/search?q=invoice&page="+strconv.Itoa(maxPage))
	if rec.Code != http.StatusOK {
		t.Fatalf("page %d: status %d: %s", maxPage, rec.Code, rec.Body)
	}
	if got, want := r.searchCalls[0].Offset, (maxPage-1)*25; got != want {
		t.Errorf("offset %d, want %d", got, want)
	}
	const defaultPageSize = 50 // web.page_size, unless the person changed it
	if maxPage*defaultPageSize < 1_000_000 {
		t.Errorf("a million messages at %d to a page must be reachable: %d pages are %d messages", defaultPageSize, maxPage, maxPage*defaultPageSize)
	}
}

// The search page has the two places for the pager that the script fills: one above the results, one below them. Both are
// hidden until there is more than one page, and both are named for a screen reader.
func TestTheSearchPageHasAPagerAboveAndBelowTheResults(t *testing.T) {
	rec := get(t, newLocal(t, &fakeReader{}), local, "/")
	page := rec.Body.String()
	for _, want := range []string{`id="pager-top"`, `id="pager"`, `id="summary"`, `id="results"`} {
		if strings.Count(page, want) != 1 {
			t.Errorf("the search page has %s once: %d", want, strings.Count(page, want))
		}
	}
	top, bottom, list := strings.Index(page, `id="pager-top"`), strings.Index(page, `id="pager"`), strings.Index(page, `id="results"`)
	if !(top < list && list < bottom) {
		t.Errorf("one pager is above the results and one below them: %d %d %d", top, list, bottom)
	}
	for _, id := range []string{`id="pager-top"`, `id="pager"`} {
		i := strings.Index(page, id)
		tag := page[i : i+strings.Index(page[i:], ">")]
		if !strings.Contains(tag, "hidden") || !strings.Contains(tag, `aria-label="Pages"`) {
			t.Errorf("%s starts hidden and has a name: %s", id, tag)
		}
	}
	// the buttons of the old pager are not there any more: the script builds the pagers
	for _, gone := range []string{`id="prev"`, `id="next"`, `id="pageno"`} {
		if strings.Contains(page, gone) {
			t.Errorf("%s belongs to the old pager", gone)
		}
	}
}
