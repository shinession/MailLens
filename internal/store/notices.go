package store

import (
	"context"
	"time"

	"maillens/internal/model"
)

// Notices is what a hook needs from the database: the unread mail it may tell about, and a record of what it has decided,
// so that no mail is told about twice and a restart does not tell again.
type Notices interface {
	// UnreadDue returns the unread messages of one folder that the query lets through, oldest first. It reads the mail of
	// the owner of the mailbox on behalf of the program itself (nobody asks): any scope but all mail gets ErrOwnerOnly,
	// so the rule that mail text is only read inside a scope does not rest on the caller alone.
	UnreadDue(ctx context.Context, scope model.Scope, q model.NoticeQuery) ([]model.NoticeMail, error)
	// SaveNotices records what the hook decided about messages (one of the model.Notice* outcomes). A message that is gone
	// from the index is left out, and one that has an outcome keeps it. For model.NoticeSent all messages count as one notice.
	SaveNotices(ctx context.Context, hook, outcome string, ids []int64) error
	// NoticesSent is how many notices the hook sent since the time.
	NoticesSent(ctx context.Context, hook string, since time.Time) (int, error)
	// LockNotices takes the lock that keeps two processes from telling about the same mail at once. It returns ErrLocked
	// when another process holds it. The returned function releases it.
	LockNotices(ctx context.Context, hook string) (release func(), err error)
}
