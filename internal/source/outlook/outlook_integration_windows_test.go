package outlook

// These tests drive a REAL Outlook. They are skipped unless MAILLENS_TEST_OUTLOOK=1.
//
// What they do to Outlook: they create a scratch data file (maillens-test-*.pst in a temporary folder) with invented
// mail, attach it to the profile, work only with that store, and remove it again when they end. They never open, read,
// change or remove anything of the user's own stores. The helpers that write to Outlook live in this test file on
// purpose: the program itself only reads.
//
// Outlook must not be running (the test starts its own, without a window: it can only reach an Outlook that runs at
// its own privilege level), and nobody should start Outlook while the test runs. Run it with
//
//	$env:MAILLENS_TEST_OUTLOOK = "1"; go test -count=1 -v -run TestOutlook ./internal/source/outlook
//
// A store that a crashed run left in the profile is removed by the next run (its name starts with maillens-test-).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"

	"maillens/internal/model"
	"maillens/internal/source"
)

const testStorePrefix = "maillens-test-"

func needOutlook(t *testing.T) {
	t.Helper()
	if os.Getenv("MAILLENS_TEST_OUTLOOK") != "1" {
		t.Skip("MAILLENS_TEST_OUTLOOK is not 1: the tests against a real Outlook are skipped")
	}
}

func put(o *obj, name string, v interface{}) error {
	r, err := oleutil.PutProperty(o.d, name, v)
	if r != nil {
		_ = r.Clear()
	}
	return err
}

// scratch is a scratch store in the profile of the running Outlook.
type scratch struct {
	t     *testing.T
	src   *Source
	dir   string // holds the .pst and the files that become attachments
	path  string // the .pst
	key   string // the store key
	name  string // the display name
	ctx   context.Context
	clean bool
	mails int // how many mails were built, for the names of their files
}

// newScratch starts Outlook, removes the stores that a crashed run left, and creates a scratch store.
func newScratch(t *testing.T) *scratch {
	t.Helper()
	needOutlook(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	src, err := Open(Options{Stores: []string{"pst"}, StartIfNeeded: true}, log)
	if err != nil {
		t.Fatalf("Outlook: %v", err)
	}
	dir, err := os.MkdirTemp("", "maillens-outlook-test-")
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	var tag [4]byte
	_, _ = rand.Read(tag[:])
	name := testStorePrefix + hex.EncodeToString(tag[:])
	sc := &scratch{t: t, src: src, dir: dir, path: filepath.Join(dir, name+".pst"), name: name, ctx: ctx}
	t.Cleanup(sc.close)
	t.Cleanup(sc.realMailboxSweep) // runs before close: Outlook is still there

	sc.sweepStale()
	if err := src.do(ctx, func() error {
		v, err := src.ns.call("AddStoreEx", sc.path, 3) // olStoreUnicode
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatalf("create the scratch store: %v", err)
	}
	stores, err := src.Stores(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range stores {
		if strings.EqualFold(st.FilePath, sc.path) {
			sc.key = st.Key
		}
	}
	if sc.key == "" {
		t.Fatalf("the scratch store %s is not among the stores of Outlook", sc.path)
	}
	return sc
}

// removeStore detaches a store of the profile by the path of its file. It only ever touches a store whose file name
// starts with the test prefix.
func (sc *scratch) removeStore(path string) {
	if !strings.HasPrefix(strings.ToLower(filepath.Base(path)), testStorePrefix) {
		sc.t.Fatalf("refusing to remove a store that is not a scratch store: %s", path)
	}
	src := sc.src
	_ = src.do(sc.ctx, func() error {
		coll, err := src.ns.child("Stores")
		if err != nil {
			return err
		}
		defer coll.release()
		n, _ := coll.count()
		for i := 1; i <= n; i++ {
			st, err := coll.at(i)
			if err != nil {
				continue
			}
			p, _ := st.str("FilePath")
			if !strings.EqualFold(p, path) {
				st.release()
				continue
			}
			root, err := st.callChild("GetRootFolder")
			st.release()
			if err != nil {
				return err
			}
			for k, ref := range src.stores { // let go of what this program holds on the store
				if strings.EqualFold(ref.store.FilePath, path) {
					ref.obj.release()
					delete(src.stores, k)
				}
			}
			v, err := src.ns.call("RemoveStore", root.d)
			if err == nil {
				_ = v.Clear()
			}
			root.release()
			return err
		}
		return nil
	})
}

// sweepStale removes scratch stores that an earlier crashed run left in the profile.
func (sc *scratch) sweepStale() {
	var stale []string
	_ = sc.src.do(sc.ctx, func() error {
		coll, err := sc.src.ns.child("Stores")
		if err != nil {
			return err
		}
		defer coll.release()
		n, _ := coll.count()
		for i := 1; i <= n; i++ {
			st, err := coll.at(i)
			if err != nil {
				continue
			}
			if p, _ := st.str("FilePath"); strings.HasPrefix(strings.ToLower(filepath.Base(p)), testStorePrefix) {
				stale = append(stale, p)
			}
			st.release()
		}
		return nil
	})
	for _, p := range stale {
		sc.t.Logf("removing a scratch store that an earlier run left: %s", p)
		sc.removeStore(p)
	}
}

func (sc *scratch) close() {
	if sc.clean {
		return
	}
	sc.clean = true
	sc.removeStore(sc.path)
	sc.src.Close() // Outlook, started by this test, ends with its last client
	for i := 0; i < 20; i++ {
		if err := os.RemoveAll(sc.dir); err == nil {
			return
		}
		time.Sleep(time.Second)
	}
	sc.t.Logf("the scratch folder could not be removed (Outlook still holds the file?): %s", sc.dir)
}

// scratchFolder returns a mail folder of the scratch store (created when it does not exist yet). The caller releases it.
func scratchFolder(ref *storeRef, name string) (*obj, error) {
	root, err := ref.obj.callChild("GetRootFolder")
	if err != nil {
		return nil, err
	}
	defer root.release()
	subs, err := root.child("Folders")
	if err != nil {
		return nil, err
	}
	defer subs.release()
	if f, err := subs.callChild("Item", name); err == nil {
		return f, nil
	}
	return subs.callChild("Add", name, 6) // olFolderInbox: a mail folder
}

// folder runs fn with a folder of the scratch store (created when it does not exist yet).
func (sc *scratch) folder(name string, fn func(f *obj) error) {
	sc.t.Helper()
	err := sc.src.do(sc.ctx, func() error {
		f, err := scratchFolder(sc.src.stores[sc.key], name)
		if err != nil {
			return err
		}
		defer f.release()
		return fn(f)
	})
	if err != nil {
		sc.t.Fatalf("folder %s: %v", name, err)
	}
}

func (sc *scratch) sourceFolder(name string) source.Folder {
	sc.t.Helper()
	var f source.Folder
	folders, err := sc.src.Folders(sc.ctx, source.Store{Key: sc.key, Kind: "pst", DisplayName: sc.name, FilePath: sc.path})
	if err != nil {
		sc.t.Fatalf("folders: %v", err)
	}
	for _, c := range folders {
		if strings.HasSuffix(c.Path, `\`+name) {
			f = c
		}
	}
	if f.EntryID == "" {
		sc.t.Fatalf("the folder %s is not listed: %+v", name, folders)
	}
	return f
}

// writeFile makes a file that can become an attachment.
func (sc *scratch) writeFile(name, content string) string {
	p := filepath.Join(sc.dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		sc.t.Fatal(err)
	}
	return p
}

// markerSuffix ends the Message-ID of every invented mail. realMailboxSweep finds the mail of these tests by it.
const markerSuffix = "@maillens.test>"

// mail creates an invented mail in a folder of the scratch store and returns its entry id.
//
// Outlook saves a new mail item in the Drafts folder of the DEFAULT store (the real mailbox) whatever folder it was
// created in, so that way is never used. The mail is built in memory with Application.CreateItem, which stores nothing,
// written to a .msg file with SaveAs, opened from the file with OpenSharedItem, and moved into the scratch folder. The
// result is checked to be in the scratch store; a mail that is not is deleted at once and the test fails.
// mailSpec describes an invented mail: its attachments are files and mails that are attached as items.
type mailSpec struct {
	subject, body, messageID string
	files                    []string
	embedded                 []string   // the subjects of the mails to attach
	recipients               []rcptSpec // the people of the mail: SMTP addresses that are typed in, never real people
}

// rcptSpec is one recipient of an invented mail: model.RcptTo, RcptCc or RcptBcc, and an address on example.com.
type rcptSpec struct {
	kind int
	addr string
}

func (sc *scratch) mail(folder, subject, body, messageID string, attachments ...string) string {
	sc.t.Helper()
	return sc.mailFull(folder, mailSpec{subject: subject, body: body, messageID: messageID, files: attachments})
}

func (sc *scratch) mailFull(folder string, spec mailSpec) string {
	sc.t.Helper()
	subject, body, messageID := spec.subject, spec.body, spec.messageID
	attachments := spec.files
	if !strings.HasSuffix(messageID, markerSuffix) {
		sc.t.Fatalf("an invented mail needs the marker %s at the end of its Message-ID", markerSuffix)
	}
	sc.mails++
	msgPath := filepath.Join(sc.dir, fmt.Sprintf("mail-%d.msg", sc.mails))

	// 1. in memory: nothing is stored anywhere
	err := sc.src.do(sc.ctx, func() error {
		item, err := sc.src.app.callChild("CreateItem", 0) // olMailItem
		if err != nil {
			return err
		}
		defer item.release()
		if err := put(item, "Subject", subject); err != nil {
			return err
		}
		if err := put(item, "Body", body); err != nil {
			return err
		}
		if len(spec.recipients) > 0 {
			rcpts, err := item.child("Recipients")
			if err != nil {
				return err
			}
			defer rcpts.release()
			for _, r := range spec.recipients {
				rc, err := rcpts.callChild("Add", r.addr)
				if err != nil {
					return fmt.Errorf("add a recipient: %w", err)
				}
				err = put(rc, "Type", r.kind)
				rc.release()
				if err != nil {
					return fmt.Errorf("set the type of a recipient: %w", err)
				}
			}
			if v, err := rcpts.call("ResolveAll"); err == nil { // typed-in SMTP addresses resolve without a directory
				_ = v.Clear()
			}
		}
		pa, err := item.child("PropertyAccessor")
		if err != nil {
			return err
		}
		v, err := pa.call("SetProperty", "http://schemas.microsoft.com/mapi/proptag/0x1035001F", messageID)
		if err == nil {
			_ = v.Clear()
		}
		if err != nil {
			pa.release()
			return fmt.Errorf("set the Message-ID: %w", err)
		}
		// A mail has a time of delivery, which a move keeps: every invented mail gets its own.
		delivered := time.Now().UTC().Truncate(time.Second).Add(-time.Duration(sc.mails) * time.Minute)
		// go-ole would pass a time as text, which a time property refuses: hand over an OLE date by reference
		oleDate := ole.NewVariant(ole.VT_DATE, int64(math.Float64bits(float64(delivered.Unix())/86400+25569)))
		v, err = pa.call("SetProperty", "http://schemas.microsoft.com/mapi/proptag/0x0E060040", &oleDate)
		if err == nil {
			_ = v.Clear()
		}
		pa.release()
		if err != nil {
			return fmt.Errorf("set the time of delivery: %w", err)
		}
		if len(attachments)+len(spec.embedded) > 0 {
			atts, err := item.child("Attachments")
			if err != nil {
				return err
			}
			defer atts.release()
			for _, p := range attachments {
				a, err := atts.callChild("Add", p)
				if err != nil {
					return fmt.Errorf("attach %s: %w", filepath.Base(p), err)
				}
				a.release()
			}
			for _, subj := range spec.embedded {
				inner, err := sc.src.app.callChild("CreateItem", 0)
				if err != nil {
					return err
				}
				_ = put(inner, "Subject", subj)
				_ = put(inner, "Body", "the mail inside the mail")
				a, err := atts.callChild("Add", inner.d, 5)         // olEmbeddeditem
				if v, cerr := inner.call("Close", 1); cerr == nil { // olDiscard
					_ = v.Clear()
				}
				inner.release()
				if err != nil {
					return fmt.Errorf("attach a mail: %w", err)
				}
				a.release()
			}
		}
		if v, err := item.call("SaveAs", msgPath, 3); err != nil { // olMSG
			return err
		} else {
			_ = v.Clear()
		}
		if v, err := item.call("Close", 1); err == nil { // olDiscard: it was never saved to a store
			_ = v.Clear()
		}
		return nil
	})
	if err != nil {
		sc.t.Fatalf("build a mail: %v", err)
	}

	// 2. from the file into the scratch folder
	var id string
	err = sc.src.do(sc.ctx, func() error {
		ref := sc.src.stores[sc.key]
		opened, err := sc.src.ns.callChild("OpenSharedItem", msgPath)
		if err != nil {
			return err
		}
		defer opened.release()
		dest, err := scratchFolder(ref, folder)
		if err != nil {
			return err
		}
		defer dest.release()
		moved, err := opened.callChild("Move", dest.d)
		if err != nil {
			return err
		}
		defer moved.release()
		parent, err := moved.child("Parent")
		if err != nil {
			return err
		}
		sid, _ := parent.str("StoreID")
		parent.release()
		if sid != ref.storeID {
			if v, err := moved.call("Delete"); err == nil {
				_ = v.Clear()
			}
			return fmt.Errorf("SAFETY: a new mail ended up outside the scratch store and was deleted again")
		}
		id, err = moved.str("EntryID")
		return err
	})
	if err != nil {
		sc.t.Fatalf("create a mail in %s: %v", folder, err)
	}
	return id
}

// realMailboxSweep looks for mail of these tests in the default Drafts and Deleted Items folders (the real mailbox) and
// deletes it. The tests must never write there, so finding any is a failure; the sweep is the safety net.
func (sc *scratch) realMailboxSweep() {
	found := 0
	_ = sc.src.do(sc.ctx, func() error {
		for _, which := range []int{16, 3} { // Drafts, then Deleted Items, where a deleted draft goes
			f, err := sc.src.ns.callChild("GetDefaultFolder", which)
			if err != nil {
				continue
			}
			if sid, _ := f.str("StoreID"); sid == sc.src.stores[sc.key].storeID {
				f.release() // never the scratch store
				continue
			}
			items, err := f.child("Items")
			if err != nil {
				f.release()
				continue
			}
			n, _ := items.count()
			for i := n; i >= 1; i-- {
				it, err := items.at(i)
				if err != nil {
					continue
				}
				mid := ""
				if pa, err := it.child("PropertyAccessor"); err == nil {
					if v, err := pa.call("GetProperty", "http://schemas.microsoft.com/mapi/proptag/0x1035001F"); err == nil {
						mid, _ = v.Value().(string)
						_ = v.Clear()
					}
					pa.release()
				}
				if strings.HasSuffix(mid, markerSuffix) {
					found++
					if v, err := it.call("Delete"); err == nil {
						_ = v.Clear()
					}
				}
				it.release()
			}
			items.release()
			f.release()
		}
		return nil
	})
	if found > 0 {
		sc.t.Errorf("BUG: %d mail(s) of this test were found in the real mailbox (Drafts or Deleted Items) and deleted", found)
	}
}

// item runs fn with the item of the scratch store that has this entry id.
func (sc *scratch) item(entryID string, fn func(item *obj) error) error {
	return sc.src.do(sc.ctx, func() error {
		ref := sc.src.stores[sc.key]
		item, err := sc.src.ns.callChild("GetItemFromID", entryID, ref.storeID)
		if err != nil {
			return err
		}
		defer item.release()
		return fn(item)
	})
}

// scan returns what a scan of a folder lists, by subject.
func (sc *scratch) scan(folder source.Folder, since time.Time) map[string]model.Meta {
	sc.t.Helper()
	out := map[string]model.Meta{}
	err := sc.src.ListMeta(sc.ctx, folder, source.ListOptions{ModifiedSince: since}, func(m model.Meta) error {
		out[m.Subject] = m
		return nil
	})
	if err != nil {
		sc.t.Fatalf("scan (since %v): %v", since, err)
	}
	return out
}

func subjects(m map[string]model.Meta) string {
	var s []string
	for k := range m {
		s = append(s, k)
	}
	// a stable order for messages
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	return strings.Join(s, ",")
}

// ---- the tests ----

// The scan for changes stands or falls with this: does the filter mean what the program says, in UTC, strictly after?
func TestOutlookScanForChangesFilter(t *testing.T) {
	sc := newScratch(t)
	sc.mail("Filter", "m1", "first", "<m1@maillens.test>")
	time.Sleep(2200 * time.Millisecond)
	sc.mail("Filter", "m2", "second", "<m2@maillens.test>")
	time.Sleep(2200 * time.Millisecond)
	sc.mail("Filter", "m3", "third", "<m3@maillens.test>")
	f := sc.sourceFolder("Filter")

	all := sc.scan(f, time.Time{})
	if subjects(all) != "m1,m2,m3" {
		t.Fatalf("a complete scan lists the three mails, got %s", subjects(all))
	}
	m1, m2, m3 := all["m1"].ModifiedAt, all["m2"].ModifiedAt, all["m3"].ModifiedAt
	t.Logf("modification times (UTC): %v  %v  %v; machine offset %s", m1, m2, m3, time.Now().Format("-07:00"))
	if !m1.Before(m2) || !m2.Before(m3) {
		t.Fatalf("the modification times must increase with the order of creation: %v %v %v", m1, m2, m3)
	}
	if d := time.Since(m3); d < -time.Second || d > 5*time.Minute {
		t.Errorf("the table reports UTC and the clock of this machine agrees (the table rounds, so a time may be up to half a second ahead): the newest mail is %v old", d)
	}

	cases := []struct {
		name  string
		since time.Time
		want  string
	}{
		{"before everything", m1.Add(-time.Hour), "m1,m2,m3"},
		{"between the first and the second", m1.Add(m2.Sub(m1) / 2), "m2,m3"},
		{"between the second and the third", m2.Add(m3.Sub(m2) / 2), "m3"},
		{"a second before the newest", m3.Add(-time.Second), "m3"},
		// The table reports whole seconds, rounded, while Outlook keeps more: at the exact second of a mail the answer may go
		// either way, which is why a scan starts a margin before the watermark. A second on either side is exact.
		{"a second after the newest mail", m3.Add(time.Second), ""},
		{"after everything", m3.Add(time.Hour), ""},
		{"eight hours too early would list everything: this machine is not UTC", m3.Add(-8 * time.Hour), "m1,m2,m3"},
	}
	for _, c := range cases {
		got := subjects(sc.scan(f, c.since))
		if got != c.want {
			t.Errorf("%s: since %v want [%s] got [%s]", c.name, c.since.UTC().Format(time.RFC3339), c.want, got)
		}
	}

	n, err := sc.src.Count(sc.ctx, f)
	if err != nil || n != 3 {
		t.Errorf("Count: %d %v", n, err)
	}
}

// What Outlook does to the modification time and to the entry id, which the sync relies on.
func TestOutlookWhatChangesAnItem(t *testing.T) {
	sc := newScratch(t)
	id := sc.mail("Source", "mover", "text", "<mover@maillens.test>")
	sc.mail("Target", "other", "text", "<other@maillens.test>") // creates the folder
	src, dst := sc.sourceFolder("Source"), sc.sourceFolder("Target")
	before := sc.scan(src, time.Time{})["mover"]
	if before.EntryID != id {
		t.Fatalf("entry id %q vs %q", before.EntryID, id)
	}

	// reading and flagging change the modification time
	time.Sleep(2200 * time.Millisecond)
	if err := sc.item(id, func(it *obj) error {
		if err := put(it, "UnRead", false); err != nil {
			return err
		}
		if err := put(it, "Categories", "Blue category"); err != nil {
			return err
		}
		v, err := it.call("Save")
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after := sc.scan(src, time.Time{})["mover"]
	t.Logf("modification time before/after a change of flags: %v / %v", before.ModifiedAt, after.ModifiedAt)
	if !after.ModifiedAt.After(before.ModifiedAt) {
		t.Error("a change of flags and categories must move the modification time, or the scan for changes would not see it")
	}
	if got := subjects(sc.scan(src, before.ModifiedAt.Add(time.Second))); got != "mover" {
		t.Errorf("the scan for changes lists the changed mail: [%s]", got)
	}

	// a move gives the item a new entry id, and the counts of both folders change
	time.Sleep(2200 * time.Millisecond)
	var movedID string
	if err := sc.src.do(sc.ctx, func() error {
		ref := sc.src.stores[sc.key]
		item, err := sc.src.ns.callChild("GetItemFromID", id, ref.storeID)
		if err != nil {
			return err
		}
		defer item.release()
		target, err := sc.src.ns.callChild("GetFolderFromID", dst.EntryID, ref.storeID)
		if err != nil {
			return err
		}
		defer target.release()
		moved, err := item.callChild("Move", target.d)
		if err != nil {
			return err
		}
		defer moved.release()
		movedID, err = moved.str("EntryID")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if movedID == id || movedID == "" {
		t.Errorf("a moved item has a new entry id: %q -> %q (the sync matches moves by Message-ID and size because of this)", id, movedID)
	}
	moved := sc.scan(dst, time.Time{})["mover"]
	t.Logf("modification time before/after a move: %v / %v (message id kept: %v, size %d -> %d)",
		after.ModifiedAt, moved.ModifiedAt, moved.InternetMessageID == before.InternetMessageID, before.SizeBytes, moved.SizeBytes)
	if moved.InternetMessageID != "<mover@maillens.test>" || moved.SizeBytes != after.SizeBytes {
		t.Errorf("Message-ID and size survive a move, or the sync cannot follow it: %q %d (was %d)", moved.InternetMessageID, moved.SizeBytes, after.SizeBytes)
	}
	if n, _ := sc.src.Count(sc.ctx, src); n != 0 {
		t.Errorf("the source folder is empty after the move: %d", n)
	}
	if n, _ := sc.src.Count(sc.ctx, dst); n != 2 {
		t.Errorf("the target folder holds two mails: %d", n)
	}
	if got := subjects(sc.scan(dst, after.ModifiedAt.Add(time.Second))); got == "" {
		t.Log("a move does NOT move the modification time: the scan for changes cannot see a moved item, the counts must")
	} else {
		t.Log("a move moves the modification time: the scan for changes sees a moved item")
	}

	// a deleted item leaves the folder
	if err := sc.item(movedID, func(it *obj) error {
		v, err := it.call("Delete")
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n, _ := sc.src.Count(sc.ctx, dst); n != 1 {
		t.Errorf("a deleted mail is gone from its folder: %d", n)
	}
}

// The recipients decide who may see a message on the web page, so the addresses must be the SMTP addresses, in lower
// case, with the right role. Only addresses that are typed in can be made in a scratch store: an Exchange recipient (a
// distinguished name that Outlook resolves through the directory) cannot be invented, which is what "maillens check"
// reads on the real mailbox (numbers only).
func TestOutlookRecipients(t *testing.T) {
	sc := newScratch(t)
	id := sc.mailFull("Rcpt", mailSpec{
		subject: "who is on it", body: "text", messageID: "<rcpt@maillens.test>",
		recipients: []rcptSpec{
			{model.RcptTo, "Una.Example@Example.com"}, {model.RcptTo, "ben@example.com"},
			{model.RcptCc, "cleo@example.com"}, {model.RcptBcc, "dan@example.com"},
		},
	})

	got, err := sc.src.Recipients(sc.ctx, sc.key, id)
	if err != nil {
		t.Fatal(err)
	}
	type role struct {
		kind int
		addr string
	}
	var have []role
	for _, r := range got.List {
		have = append(have, role{r.Kind, r.Address})
	}
	want := []role{
		{model.RcptTo, "una.example@example.com"}, {model.RcptTo, "ben@example.com"},
		{model.RcptCc, "cleo@example.com"}, {model.RcptBcc, "dan@example.com"},
	}
	if len(have) != len(want) {
		t.Fatalf("recipients: got %v, want %v", have, want)
	}
	for i := range want {
		if have[i] != want[i] {
			t.Errorf("recipient %d: got %v, want %v", i, have[i], want[i])
		}
	}
	if got.BccNames == "" || strings.Contains(got.BccNames, "@maillens") {
		t.Errorf("the Bcc list is shown by name: %q", got.BccNames)
	}

	// reading the item for its text reads the recipients with it
	c, err := sc.src.Fetch(sc.ctx, sc.key, id, false)
	if err != nil {
		t.Fatal(err)
	}
	if !c.RecipientsRead || len(c.Recipients) != 4 || c.BccNames != got.BccNames {
		t.Errorf("Fetch hands the recipients over: read=%v n=%d bcc=%q", c.RecipientsRead, len(c.Recipients), c.BccNames)
	}

	// a mail without recipients (a note to oneself) is fine too
	bare := sc.mail("Rcpt", "nobody", "text", "<bare@maillens.test>")
	if rs, err := sc.src.Recipients(sc.ctx, sc.key, bare); err != nil || len(rs.List) != 0 {
		t.Errorf("a mail without recipients: %v %v", rs.List, err)
	}

	// an item that was deleted
	if err := sc.item(id, func(it *obj) error {
		v, err := it.call("Delete")
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, err = sc.src.Recipients(sc.ctx, sc.key, id)
	if err == nil {
		t.Error("a deleted item has no recipients to read")
	}
	t.Logf("the error for a deleted item is ErrGone: %v (%v)", errors.Is(err, source.ErrGone), err)
}

// TestOutlookQuitHeadless ends an Outlook without a window that a program of this project started and left behind (a
// program that was killed does not release it for minutes): it asks Outlook to quit, which is the only clean way, since
// killing Outlook with an open network data file can damage the file. It does nothing to an Outlook that a person runs
// with a window. MAILLENS_TEST_OUTLOOK_QUIT=1 switches it on.
func TestOutlookQuitHeadless(t *testing.T) {
	if os.Getenv("MAILLENS_TEST_OUTLOOK_QUIT") != "1" {
		t.Skip("MAILLENS_TEST_OUTLOOK_QUIT is not 1")
	}
	src, err := Open(Options{Stores: []string{"pst"}, StartIfNeeded: false}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		src.Close()
		t.Log("Outlook was reachable with GetActiveObject: it has a window or belongs to a person; left alone")
		return
	}
	src, err = Open(Options{Stores: []string{"pst"}, StartIfNeeded: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("no Outlook to quit: %v", err)
	}
	if !src.StartedByUs() {
		t.Fatal("StartedByUs must be true for an Outlook that GetActiveObject cannot reach")
	}
	if err := src.do(context.Background(), func() error {
		v, err := src.app.call("Quit")
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatalf("Quit: %v", err)
	}
	src.Close()
}
