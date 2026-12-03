package engine

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
)

// A mail can reach a store twice: a mail that its sender sent to a group that the sender belongs to is in Sent Items and, a
// few seconds later, in the folder that it was delivered to (internal/store/pg/duplicates.go says when two messages are the
// same mail, and which one keeps it). One copy is enough, and without this rule a mail that "maillens dedupe" removed would
// come back with the next scan, as Outlook still has it.
//
// twinKey is what two items must share to be asked about: the Message-ID and the first 255 characters of the subject (the
// scan cuts at 255; the index holds the whole subject).
type twinKey struct{ mid, subject string }

func twinKeyOf(m model.Meta) twinKey { return twinKey{m.InternetMessageID, firstRunes(m.Subject, 255)} }

func firstRunes(s string, n int) string {
	if len(s) <= n { // a text of n bytes has at most n characters
		return s
	}
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// dropTwins takes out of the plan the new items that are the same mail as a message that the index holds, or as another new
// item of the plan, and that rank after it: the same Message-ID, subject and text. It looks at items the index does not
// know, never at one that is stored already, and it indexes the item when the question cannot be answered: a copy in the
// index is a nuisance ("maillens dedupe" removes it), a mail that is not there is a loss. It returns how many items it took
// out.
//
// The text is read here, for the few items that have a twin by the Message-ID and the subject, because the text is what
// makes the mail the same (a sender that reuses a Message-ID for different mails does not get them merged): reading it costs
// what reading the item costs, the item is read again when it is stored. It decides again in every complete scan of the
// folder, so that an item is indexed when the mail it was left out for is gone.
//
// Among the new items of one store the one that arrived first (to the second) keeps the mail, as it does in the index; of two
// that arrived in the same second, the one that comes first in the plan does. The others are not stored at all, so the order
// of the ids does not matter here.
func (e *Engine) dropTwins(ctx context.Context, st source.Store, p *plan, known map[string]model.Known, log *slog.Logger) int {
	var fresh []model.Meta
	for _, m := range p.fetch {
		if _, stored := known[m.EntryID]; !stored && m.InternetMessageID != "" && !m.ReceivedAt.IsZero() {
			fresh = append(fresh, m)
		}
	}
	if len(fresh) == 0 {
		return 0
	}

	// 1. who has a twin by the Message-ID and the subject: in the index, or among the new items
	asks := make([]model.Twin, len(fresh))
	for i, m := range fresh {
		asks[i] = model.Twin{Meta: m}
	}
	inIndex, err := e.DB.HeldAsTwin(ctx, st.Key, asks)
	if err != nil {
		log.Warn("could not check whether the new items are mail that the index holds already: they are indexed", "error", err)
		return 0
	}
	groups := map[twinKey][]model.Meta{}
	for _, m := range fresh {
		k := twinKeyOf(m)
		groups[k] = append(groups[k], m)
	}
	var batches [][]model.Meta // the groups of two or more new items, the one that arrived first at the front
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		sort.SliceStable(g, func(i, j int) bool {
			return g[i].ReceivedAt.Truncate(time.Second).Before(g[j].ReceivedAt.Truncate(time.Second))
		})
		batches = append(batches, g)
	}
	if len(inIndex) == 0 && len(batches) == 0 {
		return 0
	}

	// 2. the text of the items that have a twin, as it would be stored
	type text struct {
		body string
		ok   bool
	}
	texts := map[string]text{}
	read := func(m model.Meta) (string, bool) {
		if t, done := texts[m.EntryID]; done {
			return t.body, t.ok
		}
		var t text
		if c, err := e.Src.Fetch(ctx, st.Key, m.EntryID, m.HasAttachments); err == nil {
			t.body, _ = truncateRunes(c.Body, e.Opt.BodyMaxChars)
			t.ok = true
		}
		texts[m.EntryID] = t
		return t.body, t.ok
	}

	drop := map[string]bool{}

	// 3. the new items whose mail the index holds: the same text
	var asked []model.Twin
	for _, m := range fresh {
		if !inIndex[m.EntryID] {
			continue
		}
		if body, ok := read(m); ok {
			asked = append(asked, model.Twin{Meta: m, Body: body, WithBody: true})
		}
	}
	if len(asked) > 0 {
		same, err := e.DB.HeldAsTwin(ctx, st.Key, asked)
		if err != nil {
			log.Warn("could not check whether the new items are mail that the index holds already: they are indexed", "error", err)
			return 0
		}
		for entry := range same {
			drop[entry] = true
		}
	}

	// 4. the new items that are the same mail as an earlier new item: the same text
	for _, g := range batches {
		var keeper *model.Meta
		var keepBody string
		for i := range g {
			m := g[i]
			if drop[m.EntryID] {
				continue
			}
			body, ok := read(m)
			if !ok {
				continue
			}
			if keeper == nil {
				keeper, keepBody = &g[i], body
				continue
			}
			if body == keepBody {
				drop[m.EntryID] = true
			}
		}
	}
	if ctx.Err() != nil || len(drop) == 0 {
		return 0
	}

	kept := p.fetch[:0]
	n := 0
	for _, m := range p.fetch {
		if drop[m.EntryID] {
			n++
			continue
		}
		kept = append(kept, m)
	}
	p.fetch = kept
	return n
}
