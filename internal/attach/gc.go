package attach

import (
	"context"
	"errors"
	"time"

	"maillens/internal/store"
)

// A clean up that would remove more than gcMassMin files and more than gcMassPercent percent of all files is refused
// unless it is allowed: it points to messages that vanished from the index by mistake.
const (
	gcMassMin     = 100
	gcMassPercent = 25
)

// ErrTooMany is returned when a clean up is refused because it would remove too many files at once.
var ErrTooMany = errors.New("refusing to remove this many attachment files at once: messages may have vanished from the index by mistake; run 'maillens gc -allow-mass-delete' if the removal is intended")

// GCOptions controls a clean up.
type GCOptions struct {
	MinAge    time.Duration // files added more recently are left alone
	DryRun    bool          // count, remove nothing
	AllowMass bool          // remove many files even though the safeguard refuses
}

// GCResult counts what a clean up found and did.
type GCResult struct {
	Orphans     int   // files that no message refers to
	Removed     int   // of those, forgotten by the index and removed from the disk
	Freed       int64 // bytes of the removed files
	Missing     int   // of the removed ones, files that were not on the disk any more
	Stray       int   // files forgotten by the index that could not be removed from the disk (in use?)
	Referenced  int   // files a message started to refer to meanwhile: left alone
	TempRemoved int   // leftovers of killed runs in the staging folder
}

// GC removes the attachment files that no message refers to any more. A file is used by as many messages as carry it, so
// it goes only when the last of them is gone from the index; the messages themselves are never touched. The index is
// asked first and the file is removed second, so a file that a message refers to is never removed.
//
// The caller holds the sync lock: a sync that saves an attachment must not run meanwhile.
func (d *Dir) GC(ctx context.Context, idx store.AttachmentIndex, opt GCOptions) (GCResult, error) {
	var res GCResult
	orphans, err := idx.Orphans(ctx, time.Now().Add(-opt.MinAge))
	if err != nil {
		return res, err
	}
	res.Orphans = len(orphans)
	total, err := idx.AttachmentTotal(ctx)
	if err != nil {
		return res, err
	}
	if !opt.AllowMass && len(orphans) > gcMassMin && int64(len(orphans))*100 > gcMassPercent*total {
		return res, ErrTooMany
	}
	if opt.DryRun {
		return res, nil
	}
	for _, o := range orphans {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		removed, err := idx.ForgetAttachment(ctx, o.UID)
		if err != nil {
			return res, err
		}
		if !removed {
			res.Referenced++
			continue
		}
		_, there := d.Size(o.UID)
		if err := d.Remove(o.UID); err != nil {
			res.Stray++
			continue
		}
		if !there {
			res.Missing++
			continue
		}
		res.Removed++
		res.Freed += o.Size
	}
	if n, err := d.SweepTemp(24 * time.Hour); err == nil {
		res.TempRemoved = n
	}
	return res, nil
}
