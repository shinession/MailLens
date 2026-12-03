// Package source defines where mail comes from. The only real implementation reads the local Outlook through COM
// (internal/source/outlook); the sync engine only knows this interface, so it can be tested with a fake.
package source

import (
	"context"
	"errors"
	"time"

	"maillens/internal/model"
)

// Store is one Outlook data store that is indexed: the primary mailbox or a PST file attached to the profile.
type Store struct {
	Key         string // stable key kept in the database
	Kind        string // "mailbox" or "pst"
	DisplayName string
	FilePath    string // the .pst file, empty for the mailbox
}

// Folder is one mail folder of a store.
type Folder struct {
	StoreKey string
	Path     string // Outlook folder path without the leading "\\", unique across stores
	EntryID  string
}

// ListOptions narrows the scan of a folder.
type ListOptions struct {
	// ModifiedSince, when not zero, limits the scan to the items modified after that time (UTC). A source that cannot
	// filter returns ErrNoFilter and the caller scans the folder completely.
	ModifiedSince time.Time
}

// AttachmentKind is what kind of attachment an item carries.
type AttachmentKind int

const (
	AttachFile  AttachmentKind = iota // a file the mail carries
	AttachMail                        // an item (usually a mail) inside the mail; it is saved as a .msg file
	AttachLink                        // a link to a file elsewhere: the mail holds no data
	AttachOther                       // an OLE object or something else that may not be saveable
)

// Attachment is one attachment of an item as Outlook lists it. Hidden attachments (the pictures a mail shows inside
// its text) and the numbered signature pictures are not listed.
type Attachment struct {
	Position int    // 1 based place in Outlook's list of the item
	FileName string // as the mail names it
	Size     int64  // the size Outlook reports, 0 when unknown
	Kind     AttachmentKind
}

// AttachmentOutcome is what happened to one listed attachment.
type AttachmentOutcome struct {
	Attachment
	Saved bool   // the data is in Dest
	Dest  string // the file the data was saved to, when Saved
	Err   error  // why the data could not be saved, when it was wanted and not saved
}

// InlineImage is a picture that the HTML of an item shows inside its text, as Outlook lists the attachment that holds it.
type InlineImage struct {
	Position  int    // 1 based place in Outlook's list of the item
	FileName  string // as the mail names it; may have no type
	Size      int64  // the size Outlook reports, 0 when unknown
	Kind      AttachmentKind
	ContentID string   // the content id of the attachment, in the form of mailhtml.CIDKey; empty when it has none
	Refs      []string // the references of the HTML that this attachment answers, in the form of mailhtml.CIDKey
}

// InlineOutcome is what happened to one picture of an item.
type InlineOutcome struct {
	InlineImage
	Saved bool   // the data is in Dest
	Dest  string // the file the data was saved to, when Saved
	Err   error  // why the data could not be saved, when it was wanted and not saved
}

// Display is what is needed to show an item the way Outlook shows it.
type Display struct {
	Format int    // Outlook's BodyFormat: 1 plain text, 2 HTML, 3 rich text
	HTML   string // the HTML of the item; empty for a plain text item
	// Recipients are the recipients with names and SMTP addresses, and RecipientsRead tells that Outlook was asked and
	// answered (an item that has none is not the same as one whose recipients could not be read).
	Recipients     model.Recipients
	RecipientsRead bool
	// Inline are the pictures that the HTML refers to and that the item holds; the ones that want accepted are saved.
	Inline []InlineOutcome
}

// Source reads mail. All methods may be slow; they stop early when ctx ends, with the limits of the underlying API.
type Source interface {
	// Stores lists the stores to index.
	Stores(ctx context.Context) ([]Store, error)
	// Folders lists the mail folders of a store. A folder that could not be listed makes the error wrap ErrPartial; the
	// folders that could be listed are still returned.
	Folders(ctx context.Context, st Store) ([]Folder, error)
	// ListMeta scans a folder in bulk and calls fn for every mail item, without reading the bodies. With
	// opt.ModifiedSince it only returns what changed since then.
	ListMeta(ctx context.Context, f Folder, opt ListOptions, fn func(model.Meta) error) error
	// Count returns how many items of every kind a folder holds. It is cheap compared with a scan.
	Count(ctx context.Context, f Folder) (int, error)
	// Fetch reads the body (and the attachment names when hasAttachments) of one item. It returns ErrGone when the item
	// no longer exists.
	Fetch(ctx context.Context, storeKey, entryID string, hasAttachments bool) (model.Content, error)
	// Attachments lists the attachments of one item and saves those that want accepts: want returns the file to save to
	// and true, or false to leave the attachment alone. It returns ErrGone when the item no longer exists.
	Attachments(ctx context.Context, storeKey, entryID string, want func(Attachment) (dest string, save bool)) ([]AttachmentOutcome, error)
	// Recipients reads the recipients of one item with their SMTP addresses, and the Bcc list as names. It is what
	// decides who may see a message: it returns ErrGone when the item no longer exists, and an error rather than a
	// shorter list when a recipient cannot be read.
	Recipients(ctx context.Context, storeKey, entryID string) (model.Recipients, error)
	// Display reads an item as it is shown: its HTML (not for a plain text item), its recipients, and the pictures its HTML
	// refers to. For every such picture it calls want, which returns the file to save to and true, or false to leave the
	// picture alone. It returns ErrGone when the item no longer exists. A recipient list that cannot be read is not an
	// error here: RecipientsRead is false then.
	Display(ctx context.Context, storeKey, entryID string, want func(InlineImage) (dest string, save bool)) (Display, error)
	// Close releases the connection.
	Close() error
}

var (
	// ErrStop is returned by a ListMeta callback to end the scan early without an error.
	ErrStop = errors.New("stop")
	// ErrPartial marks a result that is incomplete because a part of the source could not be read.
	ErrPartial = errors.New("incomplete result")
	// ErrGone means the item was deleted or moved between the scan and the read.
	ErrGone = errors.New("item no longer exists")
	// ErrNoStore means the data file that holds the item is not open in the source (a .pst file that was taken out of the
	// Outlook profile, for instance).
	ErrNoStore = errors.New("the data file of the item is not open")
	// ErrNoFilter means the source cannot scan by modification time.
	ErrNoFilter = errors.New("the source cannot filter by modification time")
)
