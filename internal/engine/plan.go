package engine

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"maillens/internal/model"
)

// plan is what a run has to do for one store, worked out from the scan of the mailbox and the stored messages.
type plan struct {
	fetch     []model.Meta         // new items, and items whose size changed: their text is read, newest first
	update    []model.MetaUpdate   // items that only changed their flags or folder: no need to read them again
	senders   []model.SenderUpdate // stored messages that lack the sender address that the scan has now
	move      []model.MoveUpdate   // items moved to another folder: the stored message follows
	remove    []int64              // stored messages whose item is gone from the mailbox
	unchanged int
}

// moveKey identifies an item across a move. A move gives the item a new entry id and, in a real Outlook, a new size (a
// few hundred bytes more: found with a real Outlook, see AGENTS.md), but the Message-ID and the time of delivery stay.
// Without a time of delivery the size has to do.
func moveKey(messageID string, received time.Time, size int64) string {
	if !received.IsZero() {
		return fmt.Sprintf("%s|t%d", messageID, received.Unix())
	}
	return fmt.Sprintf("%s|s%d", messageID, size)
}

// buildPlan compares the mailbox (current, keyed by entry id) with the index (known, keyed by entry id).
//
//   - an item the index lacks is new;
//   - an item whose size changed has new text; so has an item that could not be read the last time when retryFailed is set;
//   - an item that only changed its modification time, folder or read state (reading a mail, flagging it or
//     categorising it does this) is updated without reading it;
//   - an item the index has but the mailbox lacks is gone, unless a new item has the same Message-ID and time of delivery:
//     then the item was moved to another folder (which gives it a new entry id), and the stored message follows it.
//
// canBeGone says whether a stored message of a folder may be judged gone when its item is not in current. A folder that
// was only scanned for changes does not list the items that did not change, so nothing in it can be judged. nil means
// every folder was scanned completely.
func buildPlan(current map[string]model.Meta, known map[string]model.Known, retryFailed bool, canBeGone func(folderPath string) bool) plan {
	var p plan
	var added []model.Meta
	for id, m := range current {
		k, ok := known[id]
		if ok && k.SenderEmail == "" && m.SenderEmail != "" {
			// A message that was read when its sender had no address (the mail that the account sent itself): the address is
			// all that is missing, and a read again would only repeat what the index holds.
			p.senders = append(p.senders, model.SenderUpdate{ID: k.ID, Email: m.SenderEmail})
		}
		switch {
		case !ok:
			added = append(added, m)
		case k.SizeBytes != m.SizeBytes || (k.FetchFailed && retryFailed):
			p.fetch = append(p.fetch, m)
		case !k.ModifiedAt.Equal(m.ModifiedAt) || k.FolderPath != m.FolderPath || k.Unread != m.Unread:
			p.update = append(p.update, model.MetaUpdate{ID: k.ID, FolderPath: m.FolderPath, ModifiedAt: m.ModifiedAt, Importance: m.Importance, Unread: m.Unread})
		default:
			p.unchanged++
		}
	}

	gone := map[string][]int64{} // stored messages that could have been moved, by moveKey
	var goneOther []int64
	for id, k := range known {
		if _, ok := current[id]; ok {
			continue
		}
		if canBeGone != nil && !canBeGone(k.FolderPath) {
			continue
		}
		if k.InternetMessageID != "" {
			key := moveKey(k.InternetMessageID, k.ReceivedAt, k.SizeBytes)
			gone[key] = append(gone[key], k.ID)
		} else {
			goneOther = append(goneOther, k.ID)
		}
	}
	for _, ids := range gone {
		slices.Sort(ids)
	}

	// newest first, so that the mail people look for first becomes searchable first
	sort.Slice(added, func(i, j int) bool { return newer(added[i], added[j]) })
	for _, m := range added {
		if m.InternetMessageID != "" {
			key := moveKey(m.InternetMessageID, m.ReceivedAt, m.SizeBytes)
			if ids := gone[key]; len(ids) > 0 {
				p.move = append(p.move, model.MoveUpdate{ID: ids[0], EntryID: m.EntryID, FolderPath: m.FolderPath, ModifiedAt: m.ModifiedAt, SizeBytes: m.SizeBytes})
				gone[key] = ids[1:]
				continue
			}
		}
		p.fetch = append(p.fetch, m)
	}
	for _, ids := range gone {
		p.remove = append(p.remove, ids...)
	}
	p.remove = append(p.remove, goneOther...)

	sort.Slice(p.fetch, func(i, j int) bool { return newer(p.fetch[i], p.fetch[j]) })
	sort.Slice(p.update, func(i, j int) bool { return p.update[i].ID < p.update[j].ID })
	sort.Slice(p.senders, func(i, j int) bool { return p.senders[i].ID < p.senders[j].ID })
	sort.Slice(p.move, func(i, j int) bool { return p.move[i].ID < p.move[j].ID })
	slices.Sort(p.remove)
	return p
}

func newer(a, b model.Meta) bool {
	if !a.ReceivedAt.Equal(b.ReceivedAt) {
		return a.ReceivedAt.After(b.ReceivedAt)
	}
	return a.EntryID < b.EntryID
}

// massDelete reports whether removing n of total stored messages looks like a missing store rather than a clean up:
// more than minCount messages and more than percent of the index.
func massDelete(n, total, percent, minCount int) bool {
	return n > minCount && n*100 > percent*total
}

// MassDelete is massDelete for the commands that remove messages outside a sync run: the same safeguard, the same numbers.
func MassDelete(n, total, percent, minCount int) bool { return massDelete(n, total, percent, minCount) }

func truncateRunes(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max { // a string of at most max bytes has at most max characters
		return s, false
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i], true
		}
		n++
	}
	return s, false
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func filterFolders[T any](items []T, filter string, path func(T) string) []T {
	if filter == "" {
		return items
	}
	out := items[:0:0]
	for _, it := range items {
		if containsFold(path(it), filter) {
			out = append(out, it)
		}
	}
	return out
}

func filterKnown(known map[string]model.Known, filter string) map[string]model.Known {
	if filter == "" {
		return known
	}
	out := make(map[string]model.Known, len(known))
	for id, k := range known {
		if containsFold(k.FolderPath, filter) {
			out[id] = k
		}
	}
	return out
}

func chunks[T any](s []T, n int, fn func([]T) error) error {
	for len(s) > 0 {
		k := min(n, len(s))
		if err := fn(s[:k]); err != nil {
			return err
		}
		s = s[k:]
	}
	return nil
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}
