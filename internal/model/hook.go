package model

import "time"

// What a hook decided about a message (the column outcome of the table hook_notice). A message that has an outcome is
// never looked at by that hook again.
const (
	NoticeSent    = "sent"    // it was in a notice that the mail server accepted
	NoticeRead    = "read"    // Outlook said that it was read, when the notice was about to go out
	NoticeGone    = "gone"    // it was moved or deleted in Outlook meanwhile
	NoticeSkipped = "skipped" // it is mail from an address that is never told about (the notice's own, the account's own)
	NoticeFailed  = "failed"  // the notice could not be sent, and the tries ran out
)

// NoticeQuery says which unread mail the notice of unread mail may be about: in one folder of one store, received at or
// before ReceivedBefore (it has waited long enough) and after ReceivedAfter (it is not too old), and not decided about by
// the hook yet.
type NoticeQuery struct {
	Hook           string
	StoreKey       string
	FolderPath     string
	ReceivedBefore time.Time
	ReceivedAfter  time.Time
	BodyChars      int // how many characters of the start of the text are read
	Limit          int
}

// NoticeMail is the part of an unread message that a notice shows, and what is needed to ask Outlook about it.
type NoticeMail struct {
	ID          int64
	StoreKey    string
	EntryID     string
	ReceivedAt  time.Time
	SenderName  string
	SenderEmail string
	Subject     string
	Excerpt     string // the first BodyChars characters of the text, as stored
}
