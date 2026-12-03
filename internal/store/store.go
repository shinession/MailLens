// Package store defines what the sync engine and the web page need from the database. The PostgreSQL implementation
// is in internal/store/pg.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"maillens/internal/model"
)

var (
	// ErrLocked means another sync run holds the lock.
	ErrLocked = errors.New("another sync is already running")
	// ErrNotFound means the message does not exist.
	ErrNotFound = errors.New("message not found")
	// ErrOwnerOnly means a read that only the owner of the mailbox may do (the state of the whole index) was asked for
	// with a scope that is not all mail.
	ErrOwnerOnly = errors.New("only the owner of the mailbox may read that")
	// ErrMailboxMismatch means the schema belongs to another mailbox. Use errors.As with *MailboxMismatch for the names.
	ErrMailboxMismatch = errors.New("the schema belongs to another mailbox")
)

// MailboxMismatch says which mailbox a schema belongs to and which one tried to write to it.
type MailboxMismatch struct {
	Bound string // the store key of the mailbox the schema belongs to
	Got   string // the store key of the mailbox that is being synchronised
}

func (e *MailboxMismatch) Error() string {
	return fmt.Sprintf("%s: it holds %s, but this Outlook's mailbox is %s", ErrMailboxMismatch, e.Bound, e.Got)
}

func (e *MailboxMismatch) Unwrap() error { return ErrMailboxMismatch }

// Writer is what a sync run needs.
type Writer interface {
	// Lock takes the lock that keeps two sync runs apart. The returned function releases it.
	Lock(ctx context.Context) (release func(), err error)
	// BindMailbox checks that the schema belongs to the mailbox with this store key and, when bind is set and the schema
	// belongs to none yet, makes it belong to it. A schema that holds the messages of another mailbox belongs to that
	// one. It returns an error that wraps ErrMailboxMismatch when the schema belongs to another mailbox.
	BindMailbox(ctx context.Context, mailboxKey string, bind bool) error
	// Known returns the stored messages of a store, keyed by the Outlook entry id.
	Known(ctx context.Context, storeKey string) (map[string]model.Known, error)
	// FolderCounts returns how many messages the index holds per folder path for a store.
	FolderCounts(ctx context.Context, storeKey string) (map[string]int, error)
	// Upsert stores messages, replacing the ones with the same store and entry id. A replaced message has its
	// attachments saved again.
	Upsert(ctx context.Context, msgs []model.Message) error
	UpdateMeta(ctx context.Context, ups []model.MetaUpdate) error
	// UpdateSenders gives stored messages the sender address that they lack. A message that has a sender address is never
	// changed by it.
	UpdateSenders(ctx context.Context, ups []model.SenderUpdate) error
	Move(ctx context.Context, mvs []model.MoveUpdate) error
	Delete(ctx context.Context, ids []int64) error
	RecordRun(ctx context.Context, r model.RunRecord) error

	// ScanStates returns what the last scans left behind for the folders of a store, by folder path.
	ScanStates(ctx context.Context, storeKey string) (map[string]model.ScanState, error)
	// SaveScanStates stores the states of folders and forgets the states of the folders in forget.
	SaveScanStates(ctx context.Context, storeKey string, states []model.ScanState, forget []string) error

	// HeldElsewhere says which of the items the index holds already as a message of another store: the same Message-ID,
	// time of delivery and subject, and a message that is read completely (a mail that was copied into a .pst is the same
	// mail, and one copy is enough). It returns the entry ids. Items without a Message-ID or a time of delivery are never
	// in it.
	HeldElsewhere(ctx context.Context, storeKey string, items []model.Meta) (map[string]bool, error)
	// HeldAsTwin says which of the items the index holds already as the same mail: a message with the same Message-ID and
	// subject (and, for an item that carries its text, the same text) that is read completely and ranks before the item.
	// The messages of the mailbox rank before the others, then the message that arrived first (to the second), and a
	// message that is stored ranks before an item of the same rank, as it is the one that was indexed first. So a mail that
	// was delivered twice is held by its first copy, and a mailbox item is never the twin of a message of a data file. It
	// returns the entry ids. This is how the sync leaves out the second copy of a mail (see "maillens dedupe"). Items
	// without a Message-ID or a time of delivery are never in it.
	HeldAsTwin(ctx context.Context, storeKey string, items []model.Twin) (map[string]bool, error)

	// PendingAttachments returns the stored messages of a store that have attachments which are not saved yet, newest
	// first. With retry, messages whose attachments failed are included again.
	PendingAttachments(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error)
	// SaveAttachments replaces the attachment records of a message and marks its attachments as done. It returns
	// ErrNotFound when the message no longer exists.
	SaveAttachments(ctx context.Context, messageID int64, rows []model.AttachmentRow) error

	// PendingRecipients returns the stored messages of a store whose recipients were not read yet, newest first. A
	// message that could not be read is left out: there is nothing to open.
	PendingRecipients(ctx context.Context, storeKey string) ([]model.PendingMessage, error)
	// SaveRecipients stores who a message is about and its Bcc list, and marks its recipients as done. It returns
	// ErrNotFound when the message no longer exists.
	SaveRecipients(ctx context.Context, messageID int64, u model.RecipientsUpdate) error

	// PendingContent returns the stored messages of a store whose layout, pictures and recipients (to show) were not read
	// yet, newest first. A message that could not be read is left out: there is nothing to open. With retry, messages that
	// have a picture that failed are included again.
	PendingContent(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error)
	// SaveContent stores the HTML of a message, who it went to and the pictures its HTML shows, and marks the message as
	// done. It returns ErrNotFound when the message no longer exists.
	SaveContent(ctx context.Context, messageID int64, u model.ContentUpdate) error
}

// Reader is what the web page and the command line search need. Everything that returns mail takes the scope of the
// person who asks: mail outside the scope does not exist for them. The zero scope lets nothing through.
type Reader interface {
	// Search finds mail inside p.Scope.
	Search(ctx context.Context, p model.SearchParams) (model.SearchResult, error)
	// Message returns one message, or ErrNotFound when it does not exist or is outside the scope (the two cannot be told
	// apart, so a person cannot find out which numbers are taken).
	Message(ctx context.Context, id int64, scope model.Scope) (model.Message, error)
	// MessageAttachments lists the attachments of a stored message in Outlook's order. A message outside the scope has
	// none.
	MessageAttachments(ctx context.Context, id int64, scope model.Scope) ([]model.AttachmentRef, error)
	// MessageHTML returns the HTML of a message with the pictures it can show, or ErrNotFound as Message does. A message
	// without HTML has an empty text.
	MessageHTML(ctx context.Context, id int64, scope model.Scope) (model.MessageHTML, error)
	// Status describes the whole index. Only the owner of the mailbox may see that: any scope but all mail gets
	// ErrOwnerOnly, so the rule does not rest on the caller alone.
	Status(ctx context.Context, scope model.Scope) (model.Status, error)
	// Count is the number of messages inside the scope.
	Count(ctx context.Context, scope model.Scope) (int64, error)
	// Folders lists the folders that hold mail inside the scope, with the number of those messages.
	Folders(ctx context.Context, scope model.Scope) ([]model.FolderCount, error)
}

// AttachmentIndex is what the clean up of the attachment folder needs.
type AttachmentIndex interface {
	// Orphans lists the attachment files that no message refers to and that were added before the given time.
	Orphans(ctx context.Context, addedBefore time.Time) ([]model.StoredAttachment, error)
	// AttachmentTotal is how many attachment files the index knows.
	AttachmentTotal(ctx context.Context) (int64, error)
	// ForgetAttachment removes the record of an attachment file. It does nothing when a message refers to it.
	ForgetAttachment(ctx context.Context, uid string) (removed bool, err error)
}
