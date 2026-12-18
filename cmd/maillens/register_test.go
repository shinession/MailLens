package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
)

type boxList []model.Mailbox

func (b boxList) Mailboxes(context.Context) ([]model.Mailbox, error) { return b, nil }

func TestTheFolderOfEachMailboxOfTheRegister(t *testing.T) {
	home, err := attach.Open(filepath.Join(t.TempDir(), "home"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := attach.Open(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "not-there")
	f := &mailboxFiles{
		home: 1, homeDir: home, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		boxes:  boxList{{Number: 1, AttachmentsDir: `\\elsewhere\home`}, {Number: 2, AttachmentsDir: other.Root()}, {Number: 3, AttachmentsDir: missing}, {Number: 4}},
		opened: map[string]*attach.Dir{}, at: map[string]time.Time{},
	}
	if got := f.of(1); got != home {
		t.Errorf("the mailbox of this process uses its own folder, not the one of the register: %v", got)
	}
	if got, ok := f.of(2).(*attach.Dir); !ok || got.Root() != other.Root() {
		t.Errorf("another mailbox: %v", got)
	}
	for _, n := range []int{3, 4, 9} { // a folder that is not there, none, a mailbox that is not in the register
		if got := f.of(n); got != nil {
			t.Errorf("mailbox %d: %#v (it must be nil itself, not a nil folder)", n, got)
		}
	}
	if _, err := filepath.Glob(missing); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(missing); len(matches) != 0 {
		t.Error("the folder of another mailbox was created")
	}
	none := &mailboxFiles{home: 1, boxes: boxList{}, log: f.log, opened: map[string]*attach.Dir{}, at: map[string]time.Time{}}
	if got := none.of(1); got != nil {
		t.Errorf("a process without a folder: %#v", got)
	}
}
