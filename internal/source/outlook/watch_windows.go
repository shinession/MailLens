package outlook

import (
	"context"
	"errors"
	"fmt"

	"maillens/internal/source"
)

var _ source.Watcher = (*Source)(nil)

// olFolderInbox is the OlDefaultFolders value of the Inbox. Asking Outlook for the default folder finds it whatever
// language its user interface calls it in (a Chinese Outlook calls it 收件箱), like neverIndexedDefaultFolders.
const olFolderInbox = 6

// propMessageFlags is PR_MESSAGE_FLAGS, the property the scan reads the read state from (bit 0 is MSGFLAG_READ).
const propMessageFlags = "http://schemas.microsoft.com/mapi/proptag/0x0E070003"

// primary returns the store of the primary mailbox among the stores that are indexed, listing the stores first when that has
// not happened yet. It runs on the COM goroutine.
func (s *Source) primary() (*storeRef, error) {
	if len(s.stores) == 0 {
		if _, err := s.listStores(); err != nil {
			return nil, err
		}
	}
	for _, r := range s.stores {
		if r.store.Kind == "mailbox" {
			return r, nil
		}
	}
	return nil, fmt.Errorf("%w: the primary mailbox is not among the stores that outlook.stores asks for", source.ErrNoStore)
}

// Inbox returns the Inbox of the primary mailbox in the form the index keeps it: the store key, and the path that the
// scan gives the folder (RelFolderPath of FolderPath).
func (s *Source) Inbox(ctx context.Context) (source.Folder, error) {
	var out source.Folder
	err := s.do(ctx, func() error {
		ref, err := s.primary()
		if err != nil {
			return err
		}
		f, err := ref.obj.callChild("GetDefaultFolder", olFolderInbox)
		if err != nil {
			return fmt.Errorf("the Inbox of the mailbox: %w", err)
		}
		defer f.release()
		full, err := f.str("FolderPath")
		if err != nil || full == "" {
			return fmt.Errorf("the Inbox has no path: %v", err)
		}
		id, _ := f.str("EntryID")
		out = source.Folder{StoreKey: ref.store.Key, Path: RelFolderPath(full), EntryID: id}
		return nil
	})
	return out, err
}

// Unread asks Outlook for the read state of one item right now. It reads the flags the scan reads, and when the item does
// not give them the boolean property of the item; it opens no window and changes nothing, so the item stays as it was.
func (s *Source) Unread(ctx context.Context, storeKey, entryID string) (bool, error) {
	var unread bool
	err := s.do(ctx, func() error {
		if len(s.stores) == 0 {
			if _, err := s.listStores(); err != nil {
				return err
			}
		}
		ref, ok := s.stores[storeKey]
		if !ok {
			return fmt.Errorf("%w: %q", source.ErrNoStore, storeKey)
		}
		item, err := s.ns.callChild("GetItemFromID", entryID, ref.storeID)
		if err != nil {
			if isNotFound(err) {
				return fmt.Errorf("%w: %v", source.ErrGone, err)
			}
			return err
		}
		defer item.release()
		unread, err = itemUnread(item)
		return err
	})
	return unread, err
}

// itemUnread reads the read state of an open item: PR_MESSAGE_FLAGS through the property accessor, the way the scan reads
// it, and the UnRead property of the item when the flags are not there. An item that gives neither is not known.
func itemUnread(item *obj) (bool, error) {
	if pa, err := item.child("PropertyAccessor"); err == nil {
		v, err := pa.call("GetProperty", propMessageFlags)
		pa.release()
		if err == nil {
			flags := v.Value()
			_ = v.Clear()
			if unread, known := flagsUnread(flags); known {
				return unread, nil
			}
		}
	}
	if val, err := item.value("UnRead"); err == nil {
		if b, ok := val.(bool); ok {
			return b, nil
		}
	}
	return false, errors.New("Outlook does not say whether the item is read")
}

// OwnAddress is the SMTP address of the account that Outlook runs, or "" when Outlook does not say (an account that is not an
// Exchange account).
func (s *Source) OwnAddress(ctx context.Context) string { return s.Identity(ctx).SMTP }
