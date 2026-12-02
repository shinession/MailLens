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
	Move(ctx context.Context, mvs []model.MoveUpdate) error
	Delete(ctx context.Context, ids []int64) error
	RecordRun(ctx context.Context, r model.RunRecord) error

	// ScanStates returns what the last scans left behind for the folders of a store, by folder path.
	ScanStates(ctx context.Context, storeKey string) (map[string]model.ScanState, error)
	// SaveScanStates stores the states of folders and forgets the states of the folders in forget.
	SaveScanStates(ctx context.Context, storeKey string, states []model.ScanState, forget []string) error

	// PendingAttachments returns the stored messages of a store that have attachments which are not saved yet, newest
	// first. With retry, messages whose attachments failed are included again.
	PendingAttachments(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error)
	// SaveAttachments replaces the attachment records of a message and marks its attachments as done. It returns
	// ErrNotFound when the message no longer exists.
	SaveAttachments(ctx context.Context, messageID int64, rows []model.AttachmentRow) error
}

// Reader is what the web page and the command line search need.
type Reader interface {
	Search(ctx context.Context, p model.SearchParams) (model.SearchResult, error)
	Message(ctx context.Context, id int64) (model.Message, error)
	// MessageAttachments lists the attachments of a stored message in Outlook's order.
	MessageAttachments(ctx context.Context, id int64) ([]model.AttachmentRef, error)
	Status(ctx context.Context) (model.Status, error)
	Folders(ctx context.Context) ([]model.FolderCount, error)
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
