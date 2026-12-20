package outlook

// The kinds of items of a mail folder against the RUNNING Outlook of the person who runs the test. The mailbox is only read: no
// window, nothing marked as read, no Outlook started, and what is printed is counts and message classes, never a name, an
// address, a subject or a text. The second test makes items in memory (Application.CreateItem stores nothing), writes them to
// .msg files in a temporary folder and opens them from there, which touches no store either (AGENTS.md 10.9). The switch is the
// one of the other read-only test:
//
//	$env:MAILLENS_TEST_OUTLOOK_READONLY = "1"; go test -count=1 -v -run TestOutlookKinds ./internal/source/outlook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
)

func openRunning(t *testing.T) *Source {
	t.Helper()
	if os.Getenv("MAILLENS_TEST_OUTLOOK_READONLY") != "1" {
		t.Skip("MAILLENS_TEST_OUTLOOK_READONLY is not 1: the read-only look at the running Outlook is skipped")
	}
	src, err := Open(Options{Stores: []string{"mailbox"}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Skipf("Outlook is not running at this privilege level, and this test does not start it: %v", err)
	}
	t.Cleanup(func() { src.Close() })
	return src
}

func TestOutlookKindsOfItemsInTheRunningMailbox(t *testing.T) {
	src := openRunning(t)
	ctx := context.Background()
	stores, err := src.Stores(ctx)
	if err != nil || len(stores) != 1 {
		t.Fatalf("%d stores, %v", len(stores), err)
	}
	box := stores[0]
	folders, err := src.Folders(ctx, box)
	if err != nil && !errors.Is(err, source.ErrPartial) {
		t.Fatal(err)
	}
	classOf := func(id string) (class string) {
		_ = src.do(ctx, func() error {
			item, err := src.ns.callChild("GetItemFromID", id, src.stores[box.Key].storeID)
			if err != nil {
				return err
			}
			defer item.release()
			class, _ = item.str("MessageClass")
			return nil
		})
		return class
	}

	type tally struct{ items, read, withText, when, where, html, people, failed int }
	kinds := map[string]*tally{}
	rows, counted := 0, 0
	for _, f := range folders {
		n, err := src.Count(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		counted += n
		if err := src.ListMeta(ctx, f, source.ListOptions{}, func(m model.Meta) error {
			rows++
			if m.ReceivedAt.IsZero() || m.SenderName == "" {
				t.Errorf("an item without a time or a sender (time %v)", m.ReceivedAt)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d folders, %d items by their count, %d rows read", len(folders), counted, rows)
	if rows != counted {
		t.Errorf("%d items are in the folders and %d were read: a kind is left out (or mail arrived between the two calls)", counted, rows)
	}

	const mailSample = 40 // the mail was read before 0.3.4: a few are enough
	for _, f := range folders {
		var ids []model.Meta
		if err := src.ListMeta(ctx, f, source.ListOptions{}, func(m model.Meta) error { ids = append(ids, m); return nil }); err != nil {
			t.Fatal(err)
		}
		for _, m := range ids {
			class := classOf(m.EntryID)
			k := kinds[class]
			if k == nil {
				k = &tally{}
				kinds[class] = k
			}
			k.items++
			if isMailClass(class) && k.read+k.failed >= mailSample {
				continue
			}
			c, err := src.Fetch(ctx, box.Key, m.EntryID, m.HasAttachments)
			if err != nil || !c.RecipientsRead || c.FullSubject == "" && m.Subject != "" {
				k.failed++
				t.Errorf("%s: not read: %v, recipients read %v", class, err, c.RecipientsRead)
				continue
			}
			d, err := src.Display(ctx, box.Key, m.EntryID, func(source.InlineImage) (string, bool) { return "", false })
			if err != nil || !d.RecipientsRead {
				k.failed++
				t.Errorf("%s: not shown: %v", class, err)
				continue
			}
			if _, err := src.Recipients(ctx, box.Key, m.EntryID); err != nil {
				t.Errorf("%s: recipients: %v", class, err)
			}
			if _, err := src.Attachments(ctx, box.Key, m.EntryID, func(source.Attachment) (string, bool) { return "", false }); err != nil {
				t.Errorf("%s: attachments: %v", class, err)
			}
			if u, err := src.Unread(ctx, box.Key, m.EntryID); err != nil || u != m.Unread {
				t.Errorf("%s: unread %v, the table says %v: %v", class, u, m.Unread, err)
			}
			if m.ToNames != "" && c.FullToNames == "" {
				t.Errorf("%s: the names of To are lost", class)
			}
			k.read++
			if strings.TrimSpace(c.Body) != "" {
				k.withText++
			}
			if strings.HasPrefix(c.Body, "When 时间: ") {
				k.when++
			}
			if strings.Contains(c.Body, "Where 地点: ") {
				k.where++
			}
			if d.HTML != "" {
				k.html++
			}
			if len(c.Recipients) > 0 {
				k.people++
			}
			if isMeetingClass(class) {
				// the named property of an appointment is the same time, in local time: the clock on the wall has to agree
				var local time.Time
				_ = src.do(ctx, func() error {
					item, err := src.ns.callChild("GetItemFromID", m.EntryID, src.stores[box.Key].storeID)
					if err == nil {
						local = asTime(item.prop(appointmentSet + "820D0040"))
						item.release()
					}
					return err
				})
				if local.IsZero() || !strings.HasPrefix(c.Body, "When 时间: "+local.Format("2006-01-02")) ||
					!strings.Contains(strings.SplitN(c.Body, "\n", 2)[0], local.Format("15:04")) && !strings.Contains(c.Body, "(all day") {
					t.Errorf("%s: a meeting without its time", class)
				}
			}
		}
	}
	for _, class := range slices.Sorted(maps.Keys(kinds)) {
		k := kinds[class]
		t.Logf("%-44s items %5d, tried %4d: text %d, when %d, where %d, html %d, recipients %d, failed %d", class, k.items, k.read+k.failed, k.withText, k.when, k.where, k.html, k.people, k.failed)
	}
}

// The kinds that the mailbox of the test may not hold. Outlook makes the object of an item that it opens from a .msg file by the
// message class in the file, so an invented mail with the class of a report is read through the object of a report.
func TestOutlookKindsOfItemsFromFiles(t *testing.T) {
	src := openRunning(t)
	ctx := context.Background()
	dir := t.TempDir()
	const text = "An invented text of an invented item."
	objects := map[string]int64{} // OlObjectClass by message class, to see that the object is another one
	for i, class := range []string{
		"IPM.Note", "REPORT.IPM.Note.NDR", "REPORT.IPM.Note.DR", "REPORT.IPM.Note.IPNRN", "REPORT.IPM.Note.IPNNRN", "IPM.Outlook.Recall",
		"IPM.TaskRequest", "IPM.TaskRequest.Accept", "IPM.Sharing", "IPM.Post", "IPM.Document.txtfile", "IPM.Schedule.Meeting.Request",
		"IPM.Schedule.Meeting.Canceled", "IPM.Appointment", "IPM.Contact", "IPM.DistList", "IPM.Task", "IPM.StickyNote", "IPM.Activity", "IPM.Nobody.Knows",
	} {
		err := src.do(ctx, func() error {
			mail, err := src.app.callChild("CreateItem", 0) // in memory
			if err != nil {
				return err
			}
			defer mail.release()
			for name, v := range map[string]interface{}{"Subject": "An invented item", "Body": text, "MessageClass": class} {
				if err := put(mail, name, v); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
			path := filepath.Join(dir, fmt.Sprintf("item-%d.msg", i))
			v, err := mail.call("SaveAs", path, 9) // olMSGUnicode
			if err != nil {
				return fmt.Errorf("save: %w", err)
			}
			_ = v.Clear()
			item, err := src.ns.callChild("OpenSharedItem", path)
			if err != nil {
				return fmt.Errorf("open: %w", err)
			}
			defer item.release()
			got, _ := item.str("MessageClass")
			kind, _ := item.integer("Class")
			objects[class] = kind
			c, err := src.content(item, true)
			if err != nil {
				return fmt.Errorf("content: %w", err)
			}
			d, err := src.display(item, func(source.InlineImage) (string, bool) { return "", false })
			if err != nil {
				return fmt.Errorf("display: %w", err)
			}
			if !c.RecipientsRead || !d.RecipientsRead {
				return errors.New("the recipients were not read")
			}
			if _, err := itemUnread(item); err != nil {
				return err
			}
			t.Logf("%-32s opened as %-32s object %3d: subject %v, text %v (%d characters), html %v", class, got, kind, c.FullSubject != "", strings.Contains(c.Body, text), len([]rune(c.Body)), d.HTML != "")
			return nil
		})
		if err != nil {
			t.Errorf("%s: %v", class, err)
		}
	}
	if objects["REPORT.IPM.Note.NDR"] == objects["IPM.Note"] {
		t.Log("a report was opened as a mail: its own object was not exercised")
	}
}
