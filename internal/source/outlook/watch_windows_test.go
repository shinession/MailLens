package outlook

// A look at the RUNNING Outlook of the person who runs the test: the Inbox of the primary mailbox and the read state of a few of
// its items. It only reads: it opens no window, marks nothing as read, creates nothing, starts no Outlook (one that is not
// running skips the test) and reports counts, never a name, an address or a subject. Unlike the other tests of this folder it
// needs no scratch store, so it has a switch of its own:
//
//	$env:MAILLENS_TEST_OUTLOOK_READONLY = "1"; go test -count=1 -v -run TestOutlookInboxAndReadState ./internal/source/outlook
//
// Run it from the terminal that Outlook was started from (the same privilege level). To exercise the path of unread mail mark a
// mail of the Inbox as unread in Outlook first: without one the test says that it only saw read mail.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
)

func TestOutlookInboxAndReadStateOfTheRunningMailbox(t *testing.T) {
	if os.Getenv("MAILLENS_TEST_OUTLOOK_READONLY") != "1" {
		t.Skip("MAILLENS_TEST_OUTLOOK_READONLY is not 1: the read-only look at the running Outlook is skipped")
	}
	src, err := Open(Options{Stores: []string{"mailbox"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Skipf("Outlook is not running at this privilege level, and this test does not start it: %v", err)
	}
	defer src.Close()
	ctx := context.Background()

	// 1. the Inbox, in the form that the index keeps it
	inbox, err := src.Inbox(ctx)
	if err != nil {
		t.Fatalf("the Inbox: %v", err)
	}
	if inbox.StoreKey == "" || inbox.Path == "" || inbox.EntryID == "" {
		t.Fatalf("the Inbox has no store, path or entry id: %+v", inbox)
	}
	stores, err := src.Stores(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mailbox source.Store
	for _, st := range stores {
		if st.Kind == "mailbox" {
			mailbox = st
		}
	}
	if mailbox.Key != inbox.StoreKey {
		t.Fatalf("the Inbox is in the store %q, the primary mailbox is %q", inbox.StoreKey, mailbox.Key)
	}
	folders, err := src.Folders(ctx, mailbox)
	if err != nil && !errors.Is(err, source.ErrPartial) {
		t.Fatal(err)
	}
	// the notice asks the index for the store key and the path and for nothing else, so the path is what has to match; whether
	// the two entry ids are written the same way is only reported
	listed, sameID := false, false
	for _, f := range folders {
		if f.Path == inbox.Path {
			listed, sameID = true, f.EntryID == inbox.EntryID
		}
	}
	if !listed {
		t.Errorf("the path of the Inbox is not the one the scan gives it (%d folders listed): the index would hold the mail of the Inbox under another path, and the notice would never find it", len(folders))
	}
	t.Logf("the Inbox is one of the %d folders the scan lists, in the primary mailbox (the entry id is the same: %v)", len(folders), sameID)

	// 2. the read state of the newest items: the bulk table (what the index has) and the item (what the notice asks)
	var metas []model.Meta
	err = src.ListMeta(ctx, inbox, source.ListOptions{ModifiedSince: time.Now().Add(-14 * 24 * time.Hour)}, func(m model.Meta) error {
		metas = append(metas, m)
		if len(metas) >= 60 {
			return source.ErrStop
		}
		return nil
	})
	if err != nil && !errors.Is(err, source.ErrNoFilter) {
		t.Fatal(err)
	}
	var tableUnread, itemUnread, disagree, failed int
	for _, m := range metas {
		u, err := src.Unread(ctx, inbox.StoreKey, m.EntryID)
		if err != nil {
			failed++
			continue
		}
		if m.Unread {
			tableUnread++
		}
		if u {
			itemUnread++
		}
		if u != m.Unread {
			disagree++
		}
	}
	t.Logf("%d items of the last 14 days: %d unread by the table, %d unread by the item, %d disagree, %d could not be asked", len(metas), tableUnread, itemUnread, disagree, failed)
	if failed > 0 {
		t.Errorf("%d items could not be asked about", failed)
	}
	if disagree > 0 {
		t.Errorf("the table and the item disagree about %d items (a mail read between the two calls would do that: run the test again)", disagree)
	}

	// 3. the two ways the notice can read an item agree: the flags and the boolean property that it falls back to
	var viaFlags, viaProperty, checked, apart int
	err = src.do(ctx, func() error {
		ref := src.stores[inbox.StoreKey]
		for _, m := range metas {
			item, err := src.ns.callChild("GetItemFromID", m.EntryID, ref.storeID)
			if err != nil {
				continue
			}
			var byFlags, byProperty, haveFlags, haveProperty bool
			if pa, err := item.child("PropertyAccessor"); err == nil {
				if v, err := pa.call("GetProperty", propMessageFlags); err == nil {
					byFlags, haveFlags = flagsUnread(v.Value())
					_ = v.Clear()
				}
				pa.release()
			}
			if val, err := item.value("UnRead"); err == nil {
				byProperty, haveProperty = val.(bool)
			}
			item.release()
			if !haveFlags || !haveProperty {
				continue
			}
			checked++
			if byFlags {
				viaFlags++
			}
			if byProperty {
				viaProperty++
			}
			if byFlags != byProperty {
				apart++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d items read both ways: %d unread by the flags, %d unread by the UnRead property, %d disagree", checked, viaFlags, viaProperty, apart)
	if apart > 0 {
		t.Errorf("the flags and the UnRead property disagree about %d items", apart)
	}
	if itemUnread+viaFlags == 0 {
		t.Log("only read mail was seen: the path of unread mail was not exercised. Mark a mail of the Inbox as unread in Outlook and run the test again")
	}

	// 4. an id that is none is an error, not a state
	if u, err := src.Unread(ctx, inbox.StoreKey, "0000"); err == nil {
		t.Errorf("an entry id that is none was answered with unread=%v", u)
	}
	if _, err := src.Unread(ctx, "mailbox:nobody", "0000"); !errors.Is(err, source.ErrNoStore) {
		t.Errorf("a store that is not open: %v", err)
	}
	t.Logf("the account's own address is known: %v", src.OwnAddress(ctx) != "")
}
