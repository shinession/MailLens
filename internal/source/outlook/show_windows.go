package outlook

import (
	"context"
	"fmt"

	"maillens/internal/source"
)

// Show opens an item in a window of Outlook, the way a double click does. It needs a Source that has listed the stores
// (Stores). It returns source.ErrNoStore for an item whose data file is not open in Outlook and source.ErrGone for an item
// that is not there any more.
func (s *Source) Show(ctx context.Context, storeKey, entryID string) error {
	return s.do(ctx, func() error {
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
		v, err := item.call("Display") // not modal: the call returns when the window is up
		if err != nil {
			return fmt.Errorf("display the item: %w", err)
		}
		_ = v.Clear()
		// A window that another program opens may stay behind the windows of the person; asking the inspector to come
		// forward is the most Outlook can be asked. It is no failure when it does not.
		if insp, err := item.child("GetInspector"); err == nil {
			if v, err := insp.call("Activate"); err == nil {
				_ = v.Clear()
			}
			insp.release()
		}
		return nil
	})
}
