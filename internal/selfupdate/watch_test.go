package selfupdate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeChecker reads the version from the text of the program: "release <version>".
type fakeChecker struct {
	versions atomic.Int32
	checks   atomic.Int32
	failing  atomic.Int32 // that many -check runs fail
	onCheck  func(program string)
}

func (c *fakeChecker) Version(_ context.Context, program string) (string, error) {
	c.versions.Add(1)
	data, err := os.ReadFile(program)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(data), "release "), nil
}

func (c *fakeChecker) Config(_ context.Context, program string) error {
	c.checks.Add(1)
	if c.onCheck != nil {
		c.onCheck(program)
	}
	if c.failing.Add(-1) >= 0 {
		return errors.New("the database does not answer")
	}
	return nil
}

type counted struct {
	Source
	opened atomic.Int32
}

func (c *counted) Open(ctx context.Context, m Manifest) (io.ReadCloser, int64, error) {
	c.opened.Add(1)
	return c.Source.Open(ctx, m)
}

type watched struct {
	static, exe string
	source      *counted
	checker     *fakeChecker
	watcher     *Watcher
}

func watch(t *testing.T) *watched {
	t.Helper()
	w := &watched{static: t.TempDir(), exe: filepath.Join(t.TempDir(), "maillens.exe"), checker: &fakeChecker{}}
	put(t, w.exe, "release 0.2.1")
	w.source = &counted{Source: NewRelease(w.static, testKey)}
	w.watcher = &Watcher{Source: w.source, Checker: w.checker, Rejected: RejectedFile(w.exe), Exe: w.exe, Version: "0.2.1",
		Interval: 5 * time.Millisecond, First: time.Millisecond, Log: slog.New(slog.DiscardHandler)}
	return w
}

func (w *watched) run(d time.Duration) *Installed {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return w.watcher.Run(ctx)
}

func TestAReleaseIsPutInThePlaceOfTheRunningProgram(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.2", "release 0.2.2", testKey)
	got := w.run(10 * time.Second)
	if got == nil || got.From != "0.2.1" || got.To != "0.2.2" || got.SHA256 != hashOf("release 0.2.2") {
		t.Fatalf("installed = %+v", got)
	}
	if content(t, w.exe) != "release 0.2.2" || content(t, got.Previous) != "release 0.2.1" {
		t.Fatalf("files: %q and %q", content(t, w.exe), content(t, got.Previous))
	}
	if _, err := os.Stat(StagedPath(w.exe)); !os.IsNotExist(err) {
		t.Errorf("the copy is still there: %v", err)
	}
	if note, ok := TakeMarker(w.exe); !ok || note.From != "0.2.1" || note.To != "0.2.2" {
		t.Errorf("note for the new program: %+v %v", note, ok)
	}
}

func TestTheRunningVersionIsNoRelease(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.1", "release 0.2.1 built again", testKey)
	if got := w.run(100 * time.Millisecond); got != nil || w.source.opened.Load() != 0 {
		t.Fatalf("installed %+v, opened %d times", got, w.source.opened.Load())
	}
}

func TestAnOlderVersionIsTheWayBack(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.0", "release 0.2.0", testKey)
	if got := w.run(10 * time.Second); got == nil || got.To != "0.2.0" {
		t.Fatalf("installed = %+v", got)
	}
}

func TestACheckThatFailsIsTriedAgainWithoutAnotherCopy(t *testing.T) {
	w := watch(t)
	w.checker.failing.Store(3)
	publish(t, w.static, "0.2.2", "release 0.2.2", testKey)
	if got := w.run(10 * time.Second); got == nil || w.checker.checks.Load() != 4 || w.source.opened.Load() != 1 {
		t.Fatalf("installed %+v after %d checks and %d copies", got, w.checker.checks.Load(), w.source.opened.Load())
	}
}

func TestAProgramThatSaysAnotherVersionIsNotTriedAgain(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.2", "release 0.2.3", testKey)
	if got := w.run(100 * time.Millisecond); got != nil || w.checker.versions.Load() != 1 || content(t, w.exe) != "release 0.2.1" {
		t.Fatalf("installed %+v, asked %d times", got, w.checker.versions.Load())
	}
	publish(t, w.static, "0.2.2", "release 0.2.2", testKey)
	if got := w.run(10 * time.Second); got == nil {
		t.Fatal("the repaired release was not installed")
	}
}

func TestAReleaseThatWasTakenBackStaysOutUntilAnotherBuild(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.2", "release 0.2.2", testKey)
	if err := w.watcher.Rejected.Add(Rejection{SHA256: hashOf("release 0.2.2"), Version: "0.2.2", Reason: "it did not start"}); err != nil {
		t.Fatal(err)
	}
	if got := w.run(100 * time.Millisecond); got != nil || w.source.opened.Load() != 0 {
		t.Fatalf("installed %+v", got)
	}
	publish(t, w.static, "0.2.3", "release 0.2.3", testKey)
	if got := w.run(10 * time.Second); got == nil || got.To != "0.2.3" {
		t.Fatalf("installed = %+v", got)
	}
}

func TestAReleaseWithAWrongSignatureIsNotCopied(t *testing.T) {
	w := watch(t)
	publish(t, w.static, "0.2.2", "release 0.2.2", "other key")
	if got := w.run(100 * time.Millisecond); got != nil || w.source.opened.Load() != 0 {
		t.Fatalf("installed %+v", got)
	}
}

func TestTheListOfReleasesTakenBack(t *testing.T) {
	list := RejectedFile(filepath.Join(t.TempDir(), "maillens.exe"))
	if reason, no := list.Reason("ab"); no {
		t.Fatalf("empty list: %q", reason)
	}
	for i := range keepRejected + 3 {
		if err := list.Add(Rejection{SHA256: hashOf(strings.Repeat("x", i)), Version: "1", Reason: "r"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, no := list.Reason(hashOf("")); no {
		t.Error("the oldest entries are dropped")
	}
	if reason, no := list.Reason(strings.ToUpper(hashOf(strings.Repeat("x", keepRejected+2)))); !no || reason != "r" {
		t.Errorf("newest entry: %q %v", reason, no)
	}
	put(t, string(list), "not a list")
	if reason, no := list.Reason("ab"); !no || !strings.Contains(reason, "cannot be read") {
		t.Errorf("a broken list keeps releases out: %q %v", reason, no)
	}
	if err := list.Add(Rejection{SHA256: "ab", Reason: "new"}); err != nil {
		t.Fatal(err)
	}
	if reason, no := list.Reason("ab"); !no || reason != "new" {
		t.Errorf("after the list was written again: %q %v", reason, no)
	}
}

// A virus scanner or a folder window that holds the copied program (to read it, as they do) does not keep it out: a
// copy of it takes the place of the running program.
func TestAHeldCopyIsStillPutInPlace(t *testing.T) {
	w := watch(t)
	w.checker.onCheck = func(program string) { hold(t, program) }
	publish(t, w.static, "0.2.2", "release 0.2.2", testKey)
	got := w.run(10 * time.Second)
	if got == nil || content(t, w.exe) != "release 0.2.2" {
		t.Fatalf("installed = %+v", got)
	}
}
