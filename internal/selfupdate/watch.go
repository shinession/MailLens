package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

// Watcher looks for a release now and then and puts its program in the place of the running one. Nothing waits for a
// quiet moment: the running service goes on until the new program has taken its port over.
type Watcher struct {
	Source   Source
	Checker  Checker
	Rejected Rejected
	Exe      string // the file of the running program
	Version  string // the version that runs
	Interval time.Duration
	First    time.Duration // until the first look; 10 s when zero
	Log      *slog.Logger

	pending     *pending
	lastFailure string
}

// Installed is a new program that has taken the place of the running one on disk and is to be started.
type Installed struct {
	From, To string
	SHA256   string
	Previous string // where the file of the running program was kept
}

// pending is the release the watcher works on.
type pending struct {
	manifest  Manifest
	copied    bool   // the program is next to the running one, with the size and the sha256 of the manifest
	announced bool   // its copy has been logged
	givenUp   string // why this release is not tried again until the manifest changes
}

// Run looks until a new program is in place, which it returns, or until ctx ends (nil).
func (w *Watcher) Run(ctx context.Context) *Installed {
	staged := StagedPath(w.Exe)
	_ = os.Remove(staged)
	_ = os.Remove(staged + ".part")
	first := w.First
	if first <= 0 {
		first = 10 * time.Second
	}
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		installed, step, err := w.look(ctx)
		if installed != nil {
			return installed
		}
		if ctx.Err() == nil {
			w.report(step, err)
		}
		timer.Reset(w.Interval)
	}
}

// report logs why a look did not bring a release forward. The same text is only logged once until a look goes through.
func (w *Watcher) report(step string, err error) {
	if err == nil {
		w.lastFailure = ""
		return
	}
	if err.Error() == w.lastFailure {
		return
	}
	w.lastFailure = err.Error()
	w.Log.Warn("automatic update: a step failed; the service runs on as it is", "step", step, "error", err)
}

func (w *Watcher) look(ctx context.Context) (installed *Installed, step string, err error) {
	m, err := w.Source.Manifest(ctx)
	if err != nil {
		return nil, "manifest", err
	}
	if SameVersion(m.LatestVersion, w.Version) {
		w.drop()
		return nil, "", nil
	}
	if w.pending == nil || w.pending.manifest != m {
		w.drop()
		w.pending = &pending{manifest: m}
	}
	p := w.pending
	if p.givenUp != "" {
		return nil, "program", errors.New(p.givenUp)
	}
	if reason, no := w.Rejected.Reason(m.SHA256); no {
		return nil, "rejected", fmt.Errorf("version %s was taken back on this computer (%s); publish another build", m.LatestVersion, reason)
	}
	staged := StagedPath(w.Exe)
	if p.copied {
		// A virus scanner may have taken the program away after it was copied.
		if st, err := os.Stat(staged); err != nil || st.Size() != m.Size {
			p.copied = false
		}
	}
	if !p.copied {
		if !p.announced {
			p.announced = true
			w.Log.Info("automatic update: another version is released, copying it", "running", w.Version, "released", m.LatestVersion, "size", m.Size)
		}
		if err := Download(ctx, w.Source, m, staged); err != nil {
			return nil, "copy", err
		}
		p.copied = true
	}
	version, err := w.Checker.Version(ctx, staged)
	if err != nil {
		return nil, "program", err
	}
	if !SameVersion(version, m.LatestVersion) {
		p.givenUp = fmt.Sprintf("the program of the release says it is version %s, but the manifest says %s", version, m.LatestVersion)
		p.copied = false
		_ = os.Remove(staged)
		return nil, "program", errors.New(p.givenUp)
	}
	if err := w.Checker.Config(ctx, staged); err != nil {
		return nil, "check", err // tried again: the database or a service of the sign-in may only be away for a moment
	}
	// A copy takes the place of the running program: a virus scanner or a folder window may hold the copied file.
	next, err := PrepareNext(w.Exe, staged, m.SHA256)
	if err != nil {
		return nil, "install", err // tried again: what holds the file lets it go
	}
	previous, err := Swap(w.Exe, next, w.Version)
	if err != nil {
		p.givenUp = "the new program could not be put in place: " + err.Error()
		p.copied = false
		return nil, "install", errors.New(p.givenUp)
	}
	_ = os.Remove(staged) // the copy took its place; what still holds it lets the next start of Run remove it
	if err := WriteMarker(w.Exe, Marker{From: w.Version, To: m.LatestVersion, SHA256: m.SHA256, At: time.Now()}); err != nil {
		w.Log.Warn("automatic update: the note for the new program could not be written", "error", err)
	}
	w.pending, w.lastFailure = nil, ""
	w.Log.Info("automatic update: the new program is in place", "from", w.Version, "to", m.LatestVersion, "previous_program", previous)
	return &Installed{From: w.Version, To: m.LatestVersion, SHA256: m.SHA256, Previous: previous}, "", nil
}

// drop forgets the release that was worked on and deletes its copy.
func (w *Watcher) drop() {
	if w.pending == nil {
		return
	}
	w.pending = nil
	staged := StagedPath(w.Exe)
	_ = os.Remove(staged)
	_ = os.Remove(staged + ".part")
}
