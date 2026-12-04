package source

import "context"

// Watcher is what the notice of unread mail (internal/hook) asks of Outlook: where the Inbox of the mailbox is, whether a
// message is unread right now, and which address the account has. It is an interface of its own so that the sync does not
// grow for it and the hook is tested with a fake. The implementation only reads: it opens no window, marks nothing as read
// and starts no Outlook.
type Watcher interface {
	// Inbox returns the Inbox of the primary mailbox, with the store key and the folder path in the form the index keeps
	// them (Folder.StoreKey, Folder.Path), whatever language the names of Outlook's folders are in. It returns ErrNoStore
	// when Outlook has no primary mailbox among the stores that are indexed.
	Inbox(ctx context.Context) (Folder, error)
	// Unread says whether the item is unread in Outlook right now, which can differ from the index (it is as old as the
	// last sync). It returns ErrGone when the item no longer exists (it was moved or deleted) and ErrNoStore when its data
	// file is not open; any other error means that Outlook could not say.
	Unread(ctx context.Context, storeKey, entryID string) (bool, error)
	// OwnAddress is the SMTP address of the account that Outlook runs, in lower case, or "" when Outlook does not say.
	OwnAddress(ctx context.Context) string
	// Close releases the connection.
	Close() error
}
