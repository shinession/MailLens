package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// saveAttachments saves the attachments of the messages of a store that have none saved yet, newest first. A message is
// done when its attachment records are written; an interrupted run leaves the others pending for the next one.
func (e *Engine) saveAttachments(ctx context.Context, st source.Store, left *int, res *Result, log *slog.Logger) error {
	a := e.Attach
	if a == nil || a.Files == nil {
		return nil
	}
	pending, err := e.DB.PendingAttachments(ctx, st.Key, e.Opt.RetryFailed)
	if err != nil {
		return fmt.Errorf("find the messages whose attachments are not saved: %w", err)
	}
	if e.Opt.Limit > 0 {
		if len(pending) > *left {
			log.Info("limit reached: the attachments of the newest messages are saved in this run", "limit", e.Opt.Limit, "waiting", len(pending)-*left)
			pending = pending[:*left]
		}
		*left -= len(pending)
	}
	if len(pending) == 0 {
		return nil
	}
	log.Info("saving attachments", "messages", len(pending))

	r := &res.Attachments
	start := time.Now()
	lastLog := start
	sliceStart := e.now()
	var diskErr error
	for i, p := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Opt.AttachmentSlice > 0 && e.now().Sub(sliceStart) >= e.Opt.AttachmentSlice {
			// the time of this run for attachments is used up: the rest waits, and the next run looks for new mail first
			r.Remaining += len(pending) - i
			log.Info("the time slice for attachments is used up, the rest follows in the next run", "messages_left", len(pending)-i)
			break
		}
		if i%20 == 0 {
			if diskErr = e.checkFreeSpace(a); diskErr != nil {
				return diskErr
			}
		}
		if err := e.saveMessageAttachments(ctx, st, p, r, log); err != nil {
			return err
		}
		if time.Since(lastLog) >= 30*time.Second {
			done := i + 1
			rate := float64(done) / time.Since(start).Seconds()
			eta := time.Duration(float64(len(pending)-done) / rate * float64(time.Second)).Round(time.Second)
			log.Info("attachment progress", "messages", done, "of", len(pending), "new_files", r.Saved, "known_files", r.Known,
				"megabytes", r.Bytes>>20, "per_second", fmt.Sprintf("%.1f", rate), "eta", eta)
			lastLog = time.Now()
		}
		if e.Opt.Pause > 0 {
			select {
			case <-time.After(e.Opt.Pause):
			case <-ctx.Done():
			}
		}
	}
	log.Info("attachments saved", "messages", r.Messages, "new_files", r.Saved, "known_files", r.Known, "skipped", r.Skipped,
		"failed", r.Failed, "megabytes", r.Bytes>>20)
	return nil
}

// checkFreeSpace refuses to go on when the disk of the attachment folder is nearly full.
func (e *Engine) checkFreeSpace(a *Attachments) error {
	if a.MinFree <= 0 {
		return nil
	}
	free, err := a.Files.FreeBytes()
	if err != nil {
		return nil // not knowing the free space is no reason to stop
	}
	if free < a.MinFree {
		return fmt.Errorf("the disk of the attachment folder has %d MB free, less than attachments.min_free_mb (%d MB): saving attachments stopped",
			free>>20, a.MinFree>>20)
	}
	return nil
}

// fileTypeOf is the type an attachment is stored under: its extension, and .msg for a mail inside the mail.
func fileTypeOf(a source.Attachment) string {
	t := attach.TypeOf(a.FileName)
	if t == "bin" && a.Kind == source.AttachMail {
		return "msg"
	}
	return t
}

// saveMessageAttachments lets Outlook save the wanted attachments of one message into the staging folder, moves them
// into place by their MD5, and writes the records of the message.
func (e *Engine) saveMessageAttachments(ctx context.Context, st source.Store, p model.PendingMessage, r *AttachResult, log *slog.Logger) error {
	a := e.Attach
	reason := map[int]string{} // why an attachment was left alone, by position
	var staged []string
	defer func() {
		for _, t := range staged {
			a.Files.Discard(t) // what was not committed (a failed run); a committed file is gone from the staging folder
		}
	}()
	want := func(att source.Attachment) (string, bool) {
		typ := fileTypeOf(att)
		switch {
		case att.Kind == source.AttachLink:
			reason[att.Position] = model.AttLink
			return "", false
		case a.SkipTypes[typ]:
			reason[att.Position] = model.AttSkippedType
			return "", false
		case a.MaxBytes > 0 && att.Size > a.MaxBytes:
			reason[att.Position] = model.AttSkippedSize
			return "", false
		}
		tmp, err := a.Files.TempPath()
		if err != nil {
			reason[att.Position] = model.AttError
			return "", false
		}
		staged = append(staged, tmp)
		return tmp, true
	}

	outcomes, err := e.Src.Attachments(ctx, st.Key, p.EntryID, want)
	switch {
	case errors.Is(err, source.ErrGone):
		r.Gone++ // the next scan sorts the message out
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		// Leave the message pending: the next run tries again. One bad item must not stop the others.
		r.Failed++
		log.Warn("the attachments of a message could not be read", "message_id", p.ID, "error", err)
		return nil
	}

	sort.Slice(outcomes, func(i, j int) bool { return outcomes[i].Position < outcomes[j].Position })
	rows := make([]model.AttachmentRow, 0, len(outcomes))
	for _, o := range outcomes {
		row := model.AttachmentRow{Position: o.Position, FileName: o.FileName, Size: o.Size}
		switch {
		case o.Saved:
			typ := fileTypeOf(o.Attachment)
			stored, err := a.Files.Commit(o.Dest, typ)
			if err != nil {
				row.State = model.AttError
				r.Failed++
				log.Warn("an attachment could not be stored", "message_id", p.ID, "error", err)
				break
			}
			row.UID, row.MD5, row.Type, row.Size, row.State = stored.UID, stored.MD5, stored.Type, stored.Size, model.AttSaved
			if stored.New {
				r.Saved++
				r.Bytes += stored.Size
			} else {
				r.Known++
			}
		case o.Err != nil:
			row.State = model.AttError
			r.Failed++
			log.Warn("Outlook could not save an attachment", "message_id", p.ID, "error", o.Err)
		default:
			row.State = cmpReason(reason[o.Position])
			if row.State == model.AttError {
				r.Failed++
			} else {
				r.Skipped++
			}
		}
		rows = append(rows, row)
	}
	if err := e.DB.SaveAttachments(ctx, p.ID, rows); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			r.Gone++ // the message was removed from the index meanwhile
			return nil
		}
		return fmt.Errorf("record the attachments of a message: %w", err)
	}
	r.Messages++
	return nil
}

func cmpReason(s string) string {
	if s == "" {
		return model.AttError
	}
	return s
}
