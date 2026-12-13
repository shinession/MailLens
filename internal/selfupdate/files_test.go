package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// fileRelease is a release folder with the program of a manifest.
func fileRelease(t *testing.T, program []byte) (Source, Manifest) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "maillens.exe"), program)
	return NewRelease(dir, "k"), Manifest{LatestVersion: "9.9.9", SHA256: sum(program), PackageURL: "maillens.exe", Size: int64(len(program))}
}

// streamSource gives a program that it reads from r, of a size it does not say.
type streamSource struct {
	open func(ctx context.Context) io.Reader
}

func (s streamSource) Address() string { return "stream" }
func (s streamSource) Manifest(context.Context) (Manifest, error) {
	return Manifest{}, errors.New("none")
}
func (s streamSource) Open(ctx context.Context, _ Manifest) (io.ReadCloser, int64, error) {
	return io.NopCloser(s.open(ctx)), -1, nil
}

// brokenReader gives a part of a program, then fails.
type brokenReader struct{ part io.Reader }

func (b *brokenReader) Read(p []byte) (int, error) {
	if n, err := b.part.Read(p); err != io.EOF {
		return n, err
	}
	return 0, errors.New("the share went away")
}

// stalledReader gives the start of a program and then nothing, until ctx ends.
type stalledReader struct {
	ctx  context.Context
	sent bool
}

func (s *stalledReader) Read(p []byte) (int, error) {
	if !s.sent {
		s.sent = true
		return copy(p, "the start"), nil
	}
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func TestStagedAndPreviousPathsKeepTheFolderAndTheExtension(t *testing.T) {
	exe := filepath.Join("d:", "dg", "maillens.exe")
	if got, want := StagedPath(exe), filepath.Join("d:", "dg", "maillens.new.exe"); got != want {
		t.Errorf("StagedPath = %q, want %q", got, want)
	}
	if got, want := PreviousPath(exe, "v0.1.2"), filepath.Join("d:", "dg", "maillens.old-0.1.2.exe"); got != want {
		t.Errorf("PreviousPath = %q, want %q", got, want)
	}
	if got := PreviousPath(exe, `1.0/..\x`); filepath.Dir(got) != filepath.Join("d:", "dg") {
		t.Errorf("a version made the path leave its folder: %q", got)
	}
	if got := StagedPath("maillens"); got != "maillens.new" {
		t.Errorf("StagedPath without an extension = %q", got)
	}
}

func TestDownloadKeepsOnlyAProgramThatIsTheOneOfTheManifest(t *testing.T) {
	program := []byte("the new program")
	ctx := context.Background()

	t.Run("matching", func(t *testing.T) {
		src, m := fileRelease(t, program)
		dest := filepath.Join(t.TempDir(), "maillens.new.exe")
		if err := Download(ctx, src, m, dest); err != nil {
			t.Fatalf("Download: %v", err)
		}
		if got := readFile(t, dest); got != string(program) {
			t.Fatalf("got %q", got)
		}
		if exists(dest + ".part") {
			t.Error("the .part file was left")
		}
	})

	for name, tweak := range map[string]func(*Manifest){
		"another size": func(m *Manifest) { m.Size++ },
		"another hash": func(m *Manifest) { m.SHA256 = sum([]byte("something else")) },
	} {
		t.Run(name, func(t *testing.T) {
			src, m := fileRelease(t, program)
			tweak(&m)
			dest := filepath.Join(t.TempDir(), "maillens.new.exe")
			if err := Download(ctx, src, m, dest); !errors.Is(err, ErrMismatch) {
				t.Fatalf("got %v, want an ErrMismatch", err)
			}
			if exists(dest) || exists(dest+".part") {
				t.Error("a program that does not match was kept")
			}
		})
	}

	t.Run("a stream that is longer than the manifest says", func(t *testing.T) {
		src := streamSource{func(context.Context) io.Reader { return strings.NewReader(string(program) + " and more") }}
		m := Manifest{LatestVersion: "9.9.9", SHA256: sum(program), PackageURL: "maillens.exe", Size: int64(len(program))}
		dest := filepath.Join(t.TempDir(), "maillens.new.exe")
		if err := Download(ctx, src, m, dest); !errors.Is(err, ErrMismatch) {
			t.Fatalf("got %v, want an ErrMismatch", err)
		}
		if exists(dest) || exists(dest+".part") {
			t.Error("a program that does not match was kept")
		}
	})

	t.Run("a connection that breaks", func(t *testing.T) {
		src := streamSource{func(context.Context) io.Reader { return &brokenReader{strings.NewReader("only a part")} }}
		m := Manifest{LatestVersion: "9.9.9", SHA256: sum(program), PackageURL: "maillens.exe", Size: 100}
		dest := filepath.Join(t.TempDir(), "maillens.new.exe")
		err := Download(ctx, src, m, dest)
		if err == nil || errors.Is(err, ErrMismatch) {
			t.Fatalf("got %v, want a read error that is not a mismatch", err)
		}
		if exists(dest) || exists(dest+".part") {
			t.Error("a part of the program was kept")
		}
	})

	t.Run("a program that cannot be opened", func(t *testing.T) {
		src, m := fileRelease(t, program)
		m.PackageURL = "missing.exe"
		if err := Download(ctx, src, m, filepath.Join(t.TempDir(), "x.exe")); err == nil || errors.Is(err, ErrMismatch) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestDownloadGivesUpOnASourceThatStopsSending(t *testing.T) {
	old := downloadIdle
	downloadIdle = 150 * time.Millisecond
	t.Cleanup(func() { downloadIdle = old })

	src := streamSource{func(ctx context.Context) io.Reader { return &stalledReader{ctx: ctx} }}
	m := Manifest{LatestVersion: "0.1.3", SHA256: strings.Repeat("0", 64), PackageURL: "maillens.exe", Size: 100}
	dest := filepath.Join(t.TempDir(), "maillens.new.exe")

	started := time.Now()
	err := Download(context.Background(), src, m, dest)
	if err == nil || !strings.Contains(err.Error(), "nothing was received") {
		t.Fatalf("Download = %v, want the stop to be said", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("giving up took %s", took)
	}
	if exists(dest) || exists(dest+".part") {
		t.Error("a part of the program was left")
	}
}

func TestSwapPutsTheStagedProgramInPlaceAndKeepsTheOldOne(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	staged := StagedPath(exe)
	writeFile(t, exe, []byte("old"))
	writeFile(t, staged, []byte("new"))
	// an older copy of the same version is replaced
	writeFile(t, PreviousPath(exe, "0.1.2"), []byte("stale"))

	previous, err := Swap(exe, staged, "0.1.2")
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if previous != PreviousPath(exe, "0.1.2") {
		t.Errorf("previous = %q", previous)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("the program is %q", got)
	}
	if got := readFile(t, previous); got != "old" {
		t.Errorf("the kept program is %q", got)
	}
	if exists(staged) {
		t.Error("the staged file is still there")
	}
}

func TestSwapGivesTheRunningProgramBackWhenTheNewOneIsMissing(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	writeFile(t, exe, []byte("old"))

	if _, err := Swap(exe, StagedPath(exe), "0.1.2"); err == nil {
		t.Fatal("Swap worked without a staged program")
	}
	if got := readFile(t, exe); got != "old" {
		t.Errorf("the program is %q, want the old one back", got)
	}
	if exists(PreviousPath(exe, "0.1.2")) {
		t.Error("a kept copy was left")
	}
}

// A copy of the same version that is still in use cannot be replaced: the launcher that was started from it runs on.
// The copy stays, and the program that is replaced now is kept under a name of its own.
func TestSwapKeepsACopyOfTheSameVersionThatIsStillInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to delete or replace a file that is open")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	staged := StagedPath(exe)
	writeFile(t, exe, []byte("old"))
	writeFile(t, staged, []byte("new"))
	inUse := PreviousPath(exe, "0.1.2")
	writeFile(t, inUse, []byte("launcher"))
	f, err := os.Open(inUse)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	previous, err := Swap(exe, staged, "0.1.2")
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if previous == inUse || filepath.Dir(previous) != dir || !strings.HasPrefix(filepath.Base(previous), "maillens.old-0.1.2-") {
		t.Errorf("the replaced program was kept as %q", previous)
	}
	if got := readFile(t, previous); got != "old" {
		t.Errorf("the kept program is %q", got)
	}
	if got := readFile(t, inUse); got != "launcher" {
		t.Errorf("the copy in use is %q", got)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("the program is %q", got)
	}
}

// The reason the whole design works: a program that runs can be renamed, and a new file can take its name.
func TestSwapReplacesAProgramThatIsRunning(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	writeFile(t, exe, image)

	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), fakeProgram+"=hold")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "running" {
		t.Fatalf("the program did not start: %q, %v", line, err)
	}

	staged := StagedPath(exe)
	writeFile(t, staged, []byte("new"))
	previous, err := Swap(exe, staged, "0.1.2")
	if err != nil {
		t.Fatalf("Swap while the program runs: %v", err)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("the program is %d bytes, want the new one", len(got))
	}
	if !exists(previous) {
		t.Error("the running program was not kept")
	}
}

// shortWaits makes the waits for a held file short, for a test that lets one run out.
func shortWaits(t *testing.T, d time.Duration) {
	t.Helper()
	oldFree, oldSwap := freeWait, swapWait
	freeWait, swapWait = d, d
	t.Cleanup(func() { freeWait, swapWait = oldFree, oldSwap })
}

// hold opens a file the way a virus scanner or a folder window does: to read it, letting others read and write it but
// not rename or delete it (os.Open does not share the right to delete).
func hold(t *testing.T, path string) *os.File {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to rename a file that is open")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestNextPathIsNotAProgram(t *testing.T) {
	if got, want := NextPath(filepath.Join("d:", "dg", "maillens.exe")), filepath.Join("d:", "dg", "maillens.next"); got != want {
		t.Errorf("NextPath = %q, want %q", got, want)
	}
	if got := NextPath("maillens"); got != "maillens.next" {
		t.Errorf("NextPath without an extension = %q", got)
	}
}

// What happened on s3 on 2026-12-09: something held the staged program right after it was examined, so it could not be
// renamed into place, and the update was given up. The copy is made from the staged program while it is held, and the
// update goes through.
func TestAStagedProgramThatSomethingHoldsIsPutInPlaceThroughACopy(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	staged := StagedPath(exe)
	writeFile(t, exe, []byte("old"))
	writeFile(t, staged, []byte("new"))
	hold(t, staged)
	if err := os.Rename(staged, filepath.Join(dir, "probe.exe")); err == nil {
		t.Fatal("the held program could be renamed: the test does not hold it the way the failure needs")
	}

	next, err := PrepareNext(exe, staged, sum([]byte("new")))
	if err != nil {
		t.Fatalf("PrepareNext: %v", err)
	}
	if next != NextPath(exe) || exists(next+".part") {
		t.Errorf("next = %q, part left = %v", next, exists(next+".part"))
	}
	previous, err := Swap(exe, next, "0.1.2")
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("the program is %q", got)
	}
	if got := readFile(t, previous); got != "old" {
		t.Errorf("the kept program is %q", got)
	}
	if exists(next) {
		t.Error("the copy is still there")
	}
}

func TestPrepareNextOnlyCopiesTheProgramOfTheManifest(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	staged := StagedPath(exe)
	writeFile(t, staged, []byte("new"))
	writeFile(t, NextPath(exe), []byte("an older copy"))

	if _, err := PrepareNext(exe, staged, sum([]byte("other"))); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a program that is not the one of the manifest: %v, want an ErrMismatch", err)
	}
	if exists(NextPath(exe)) || exists(NextPath(exe)+".part") {
		t.Error("a copy was left")
	}
	if _, err := PrepareNext(exe, filepath.Join(dir, "missing.exe"), sum([]byte("new"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a staged program that is gone: %v, want ErrNotExist", err)
	}
	next, err := PrepareNext(exe, staged, sum([]byte("new")))
	if err != nil || readFile(t, next) != "new" {
		t.Fatalf("PrepareNext = %q, %v", next, err)
	}
}

// A virus scanner that looks at a new file lets it go after a while: the rename waits for it, and gives up when it
// does not.
func TestRenameWaitWaitsForAFileThatIsLetGo(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, from, []byte("x"))
	f := hold(t, from)
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = f.Close()
	}()
	started := time.Now()
	if err := renameWait(from, to, 5*time.Second); err != nil {
		t.Fatalf("renameWait: %v", err)
	}
	if took := time.Since(started); took < 300*time.Millisecond {
		t.Errorf("the rename went through after %s, while the file was held", took)
	}

	writeFile(t, from, []byte("y"))
	hold(t, from)
	started = time.Now()
	if err := renameWait(from, filepath.Join(dir, "c"), 300*time.Millisecond); err == nil {
		t.Fatal("a file that stays held was renamed")
	}
	if took := time.Since(started); took < 300*time.Millisecond || took > 3*time.Second {
		t.Errorf("giving up took %s", took)
	}
	if err := renameWait(filepath.Join(dir, "missing"), to, time.Minute); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

// A copy that something holds when it is to take the place of the running program: the running program gets its name
// back and the copy is left for the next try.
func TestSwapGivesTheRunningProgramBackWhenTheCopyIsHeld(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	writeFile(t, exe, []byte("old"))
	next := NextPath(exe)
	writeFile(t, next, []byte("new"))
	hold(t, next)
	shortWaits(t, 300*time.Millisecond)

	if _, err := Swap(exe, next, "0.1.2"); err == nil || !strings.Contains(err.Error(), "put the new program in place") {
		t.Fatalf("Swap = %v", err)
	}
	if got := readFile(t, exe); got != "old" {
		t.Errorf("the program is %q, want the old one back", got)
	}
	if exists(PreviousPath(exe, "0.1.2")) {
		t.Error("a kept copy was left")
	}
}

func TestPruneOldKeepsTheNewestCopies(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	writeFile(t, exe, []byte("current"))
	other := filepath.Join(dir, "maillens.exe.json")
	writeFile(t, other, []byte("{}"))
	start := time.Now().Add(-time.Hour)
	versions := []string{"0.1.1", "0.1.2", "0.1.3", "0.1.4", "0.1.5"}
	for i, v := range versions {
		p := PreviousPath(exe, v)
		writeFile(t, p, []byte(v))
		at := start.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	pruneOld(exe, 3)
	for i, v := range versions {
		if got, want := exists(PreviousPath(exe, v)), i >= 2; got != want {
			t.Errorf("version %s kept = %v, want %v", v, got, want)
		}
	}
	if !exists(exe) || !exists(other) {
		t.Error("pruneOld removed something that is not an older copy")
	}
}

func TestMarkerIsReadOnce(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "maillens.exe")
	if _, ok := TakeMarker(exe); ok {
		t.Fatal("a marker from nowhere")
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := Marker{From: "0.1.2", To: "0.1.3", SHA256: goodSHA, At: at, WaitedSeconds: 42}
	if err := WriteMarker(exe, want); err != nil {
		t.Fatal(err)
	}
	got, ok := TakeMarker(exe)
	if !ok || got.From != want.From || got.To != want.To || got.SHA256 != want.SHA256 || !got.At.Equal(at) || got.WaitedSeconds != 42 {
		t.Fatalf("got %+v, %v", got, ok)
	}
	if _, ok := TakeMarker(exe); ok {
		t.Error("the marker was read twice")
	}
	if exists(MarkerPath(exe)) || exists(MarkerPath(exe)+".tmp") {
		t.Error("a marker file was left")
	}

	writeFile(t, MarkerPath(exe), []byte("not json"))
	if _, ok := TakeMarker(exe); ok {
		t.Error("garbage was taken for a marker")
	}
	if exists(MarkerPath(exe)) {
		t.Error("the garbage was left")
	}
}
