// Package model holds the plain data types shared by the Outlook reader, the sync engine, the database and the web page.
package model

import "time"

// Meta is what the bulk scan of a folder returns for one item: everything except the body and the attachment names.
// The scan cuts long values at 255 characters (see Content).
type Meta struct {
	EntryID           string
	FolderPath        string // "<store name>\Inbox\Reports": the Outlook folder path without the leading "\\"
	InternetMessageID string
	Subject           string
	SenderName        string
	SenderEmail       string
	ToNames           string // display names as Outlook shows them
	CcNames           string
	ReceivedAt        time.Time // UTC, zero when unknown
	ModifiedAt        time.Time // UTC, zero when unknown
	SizeBytes         int64
	Importance        int // 0 low, 1 normal, 2 high
	HasAttachments    bool
}

// Content is what reading a single item adds to its Meta.
type Content struct {
	Body            string
	AttachmentNames string // file names joined with "; "

	// The scan cuts these at 255 characters, which long recipient lists easily pass, so they are read from the item as
	// well. Empty when the item has none or could not tell; the value of the scan then stands.
	FullSubject string
	FullToNames string
	FullCcNames string
}

// Message is one row of the index.
type Message struct {
	ID       int64 // database id, 0 until the message is stored
	StoreKey string
	Meta
	Content
	BodyTruncated bool
	FetchError    string // not empty when the item could not be read; the body is then empty
}

// Known is what the database holds about a stored message, for the comparison with the mailbox.
type Known struct {
	ID                int64
	FolderPath        string
	InternetMessageID string
	SizeBytes         int64
	ReceivedAt        time.Time
	ModifiedAt        time.Time
	FetchFailed       bool
}

// MetaUpdate changes the cheap fields of a stored message that Outlook changes without touching the text
// (read state, flags and categories move the modification time).
type MetaUpdate struct {
	ID         int64
	FolderPath string
	ModifiedAt time.Time
	Importance int
}

// MoveUpdate re-points a stored message at the new Outlook item after the item was moved to another folder.
type MoveUpdate struct {
	ID         int64
	EntryID    string
	FolderPath string
	ModifiedAt time.Time
	SizeBytes  int64 // a move changes the size of an item in a real Outlook
}

// ScanState is what the index remembers about the last scans of one folder, so that the next run can read only what
// changed since: the watermark is the newest modification time seen in the folder.
type ScanState struct {
	FolderPath   string
	Watermark    time.Time // zero when unknown
	ItemCount    int       // Outlook's number of items in the folder when the last scan began; -1 when unknown
	IndexedCount int       // messages of the folder in the index when the last run ended
	LastFullAt   time.Time // the last complete scan of the folder
}

// States of an attachment in the index.
const (
	AttSaved       = "saved"        // the data is in the attachment folder
	AttSkippedType = "skipped_type" // its file type is on the skip list
	AttSkippedSize = "skipped_size" // larger than attachments.max_size_mb
	AttLink        = "link"         // a link to a file elsewhere: the mail holds no data
	AttError       = "error"        // Outlook could not save it, or it could not be stored
)

// PendingMessage is a stored message whose attachments are not saved yet.
type PendingMessage struct {
	ID      int64
	EntryID string
}

// AttachmentRow is what the index records about one attachment of a message.
type AttachmentRow struct {
	Position int    // 1 based place in Outlook's list of the item
	FileName string // as the mail names it
	Size     int64  // the size of the saved file, else the size Outlook reported
	UID      string // <md5>.<type>, the file name in the attachment folder; empty when the data was not saved
	MD5      string
	Type     string // the file type: the extension, lower case, without the dot
	State    string // one of the Att* states
}

// AttachmentRef is one attachment of a stored message as the page shows it.
type AttachmentRef struct {
	Position int
	FileName string
	Size     int64
	UID      string // empty when the data was not saved
	State    string
}

// StoredAttachment is a file of the attachment folder as the index knows it.
type StoredAttachment struct {
	UID  string
	Size int64
}

// SyncActivity says what the background sync of this process is doing. The page shows it.
type SyncActivity struct {
	Enabled      bool      // "serve" runs the background sync
	State        string    // "starting", "syncing", "idle", "waiting for Outlook", "stopped"
	Detail       string    // why it waits: an error text without mail content
	Since        time.Time // when the state began
	LastFinished time.Time // the end of the last run that finished, zero if none yet
	Next         time.Time // the planned start of the next run, zero when running
}

// RunRecord is the summary of one sync run, kept in the database for the status page.
type RunRecord struct {
	StartedAt  time.Time
	FinishedAt time.Time
	Kind       string
	Added      int
	Updated    int
	Moved      int
	Deleted    int
	Failed     int
	Note       string
}

// SearchParams is one search of the index.
type SearchParams struct {
	Query       string    // web search syntax: words, "exact phrase", OR, -excluded
	From        string    // part of the sender name or address
	Since       time.Time // received at or after, zero for no limit
	Until       time.Time // received before, zero for no limit
	Folder      string    // folder path; the folder and everything below it
	Attachments bool      // only messages with attachments
	Sort        string    // "relevance" (default when there is a query) or "date"
	Limit       int
	Offset      int
}

// Hit is one search result.
type Hit struct {
	ID             int64
	Subject        string
	SenderName     string
	SenderEmail    string
	ReceivedAt     time.Time
	FolderPath     string
	HasAttachments bool
	SizeBytes      int64
	EntryID        string
	Snippet        string // plain text; matches are wrapped in the control characters MarkStart and MarkEnd
	Rank           float64
}

// The characters that mark a match inside Hit.Snippet. They cannot occur in mail text that went through the sync.
const (
	MarkStart = "\x01"
	MarkEnd   = "\x02"
)

// SearchResult is one page of results.
type SearchResult struct {
	Hits      []Hit
	HasMore   bool
	Truncated bool // relevance was computed over the newest matches only, because there are more than the limit
	Took      time.Duration
}

// Status describes the index.
type Status struct {
	Messages      int64
	Oldest        time.Time
	Newest        time.Time
	DBSizeBytes   int64
	LastRun       *RunRecord
	ServerVersion string

	Attachments        int64  // distinct files the index knows
	AttachmentBytes    int64  // their size
	AttachmentsPending int64  // messages with attachments that are not saved yet
	Mailbox            string // the mailbox the schema is bound to, empty until the first sync
}

// FolderCount is one folder of the index with the number of messages in it.
type FolderCount struct {
	Path  string
	Count int64
}
