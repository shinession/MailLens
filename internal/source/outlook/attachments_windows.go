package outlook

import (
	"context"
	"fmt"
	"strings"

	"maillens/internal/source"
)

// propAttachmentHidden is PR_ATTACHMENT_HIDDEN: Outlook sets it on the attachments that a mail shows inside its text (the
// pictures of signatures and pasted images) and does not list as attachments.
const propAttachmentHidden = "http://schemas.microsoft.com/mapi/proptag/0x7FFE000B"

// Count returns how many items of every kind a folder holds.
func (s *Source) Count(ctx context.Context, f source.Folder) (int, error) {
	n := 0
	err := s.do(ctx, func() error {
		ref, ok := s.stores[f.StoreKey]
		if !ok {
			return fmt.Errorf("unknown store %q", f.StoreKey)
		}
		folder, err := s.ns.callChild("GetFolderFromID", f.EntryID, ref.storeID)
		if err != nil {
			return fmt.Errorf("open folder %q: %w", f.Path, err)
		}
		defer folder.release()
		items, err := folder.child("Items")
		if err != nil {
			return err
		}
		defer items.release()
		n, err = items.count()
		return err
	})
	return n, err
}

// attachmentKind maps OlAttachmentType.
func attachmentKind(t int64) source.AttachmentKind {
	switch t {
	case 1: // olByValue
		return source.AttachFile
	case 4: // olByReference: a shortcut to a file on a network drive
		return source.AttachLink
	case 5: // olEmbeddeditem
		return source.AttachMail
	}
	return source.AttachOther // olOLE and what Outlook may add
}

// hiddenAttachment reports whether Outlook hides an attachment. One without the property is visible.
func hiddenAttachment(a *obj) bool {
	pa, err := a.child("PropertyAccessor")
	if err != nil {
		return false
	}
	defer pa.release()
	v, err := pa.call("GetProperty", propAttachmentHidden)
	if err != nil {
		return false // Outlook answers with an error for a property that is not there
	}
	defer func() { _ = v.Clear() }()
	return asBool(v.Value())
}

// Attachments lists the attachments of one item and saves the ones that want accepts. Hidden attachments and the
// numbered signature pictures are not listed.
func (s *Source) Attachments(ctx context.Context, storeKey, entryID string, want func(source.Attachment) (string, bool)) ([]source.AttachmentOutcome, error) {
	var out []source.AttachmentOutcome
	err := s.do(ctx, func() error {
		ref, ok := s.stores[storeKey]
		if !ok {
			return fmt.Errorf("unknown store %q", storeKey)
		}
		item, err := s.ns.callChild("GetItemFromID", entryID, ref.storeID)
		if err != nil {
			if isNotFound(err) {
				return fmt.Errorf("%w: %v", source.ErrGone, err)
			}
			return err
		}
		defer item.release()
		atts, err := item.child("Attachments")
		if err != nil {
			if isAbsent(err) {
				return nil // a kind of item that can have none
			}
			return err
		}
		defer atts.release()
		n, err := atts.count()
		if err != nil {
			return err
		}
		for i := 1; i <= n; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			a, err := atts.at(i)
			if err != nil {
				return fmt.Errorf("attachment %d: %w", i, err)
			}
			o, listed := s.attachmentOutcome(a, i, want)
			a.release()
			if listed {
				out = append(out, o)
			}
		}
		return nil
	})
	return out, err
}

// attachmentOutcome describes one attachment and, when want says so, saves it. listed is false for an attachment that
// belongs to the text of the mail.
func (s *Source) attachmentOutcome(a *obj, position int, want func(source.Attachment) (string, bool)) (o source.AttachmentOutcome, listed bool) {
	name, _ := a.str("FileName")
	if strings.TrimSpace(name) == "" {
		name, _ = a.str("DisplayName")
	}
	if IsInlineImageName(name) || hiddenAttachment(a) {
		return o, false
	}
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("attachment %d", position)
	}
	size, _ := a.integer("Size")
	kind, _ := a.integer("Type")
	att := source.Attachment{Position: position, FileName: name, Size: size, Kind: attachmentKind(kind)}
	o.Attachment = att
	if dest, save := want(att); save {
		v, err := a.call("SaveAsFile", dest)
		if err != nil {
			o.Err = err
		} else {
			_ = v.Clear()
			o.Saved, o.Dest = true, dest
		}
	}
	return o, true
}
