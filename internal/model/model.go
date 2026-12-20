// Package model holds the plain data types shared by the Outlook reader, the sync engine, the database and the web page.
package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// NormalizeAddress is the form in which an e-mail address is stored and compared: without surrounding spaces and in
// lower case.
func NormalizeAddress(a string) string { return strings.ToLower(strings.TrimSpace(a)) }

// ValidAddress reports whether a text can be the e-mail address of somebody in the form that is stored and compared:
// valid UTF-8, exactly one @ with something on both sides, and nothing in it that is a space, a control character or a
// character that separates or quotes addresses (, ; < > " and \). A placeholder such as "-" or "n/a" is not an address.
// The rule is looser than RFC 5322 on purpose and strict where it matters: what it does not accept is never matched,
// which can only hide mail from a person, never show it to somebody else.
func ValidAddress(a string) bool {
	if !utf8.ValidString(a) { // before the lower casing, which would turn an invalid byte into a valid replacement character
		return false
	}
	a = NormalizeAddress(a)
	if a == "" {
		return false
	}
	at := strings.IndexByte(a, '@')
	if at < 1 || at == len(a)-1 || strings.IndexByte(a[at+1:], '@') >= 0 {
		return false
	}
	for _, r := range a {
		if r == utf8.RuneError || unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`,;<>"\`, r) {
			return false
		}
	}
	return true
}

// Recipient kinds, as Outlook numbers them (OlMailRecipientType).
const (
	RcptTo  = 1
	RcptCc  = 2
	RcptBcc = 3
)

// Recipient is one recipient of a message as Outlook lists it.
type Recipient struct {
	Kind    int    // RcptTo, RcptCc or RcptBcc
	Name    string // the display name
	Address string // the SMTP address; empty when Outlook could not tell it (a name that never resolved)
}

// Recipients is what reading the recipients of one item returns.
type Recipients struct {
	List     []Recipient
	BccNames string // the Bcc list as Outlook shows it: names, joined with "; "
}

// recipientJSON is how a recipient is stored for display: {"k":1,"n":"Jane Doe","a":"jane@example.com"}.
type recipientJSON struct {
	K int    `json:"k"`
	N string `json:"n,omitempty"`
	A string `json:"a,omitempty"`
}

// EncodeRecipients writes the recipients of a message as the JSON that is kept with it, to show who it went to. It is
// "[]" for none. This is for the page only: who may see a message is decided by People and never by this.
func EncodeRecipients(rs []Recipient) []byte {
	out := make([]recipientJSON, 0, len(rs))
	for _, r := range rs {
		if r.Kind < RcptTo || r.Kind > RcptBcc {
			continue
		}
		out = append(out, recipientJSON{K: r.Kind, N: r.Name, A: r.Address})
	}
	b, err := json.Marshal(out)
	if err != nil { // a slice of plain structs cannot fail to encode; the empty list is the safe answer
		return []byte("[]")
	}
	return b
}

// DecodeRecipients reads what EncodeRecipients wrote. Text that is not that JSON gives no recipients.
func DecodeRecipients(b []byte) []Recipient {
	var in []recipientJSON
	if len(b) == 0 || json.Unmarshal(b, &in) != nil {
		return nil
	}
	out := make([]Recipient, 0, len(in))
	for _, r := range in {
		if r.K < RcptTo || r.K > RcptBcc {
			continue
		}
		out = append(out, Recipient{Kind: r.K, Name: r.N, Address: r.A})
	}
	return out
}

// Addresses are the lower case SMTP addresses of a message, by role, and People is everybody who is part of it: the
// sender and every recipient, each address once.
type Addresses struct {
	To, Cc, Bcc []string
	People      []string
}

// AddressesOf sorts the recipients by role and adds the sender. An entry without an address (or with a text that cannot
// be one, see ValidAddress) is left out: such a person cannot be matched by address.
func AddressesOf(senderEmail string, rs []Recipient) Addresses {
	var a Addresses
	add := func(list *[]string, addr string) {
		if !ValidAddress(addr) {
			return
		}
		addr = NormalizeAddress(addr)
		if !slices.Contains(*list, addr) {
			*list = append(*list, addr)
		}
		if !slices.Contains(a.People, addr) {
			a.People = append(a.People, addr)
		}
	}
	add(&[]string{}, senderEmail)
	for _, r := range rs {
		switch r.Kind {
		case RcptTo:
			add(&a.To, r.Address)
		case RcptCc:
			add(&a.Cc, r.Address)
		case RcptBcc:
			add(&a.Bcc, r.Address)
		}
	}
	return a
}

// Scope says which mail somebody may see: all of it (the owner of the mailbox), or only the mail whose people include
// one of the addresses. On a page that shows the mailboxes of a register (several mailboxes, one schema each), Mailboxes
// holds the scope in each mailbox by its number, and All and Addrs are not used: a mailbox that is not in it shows nothing.
// A scope in a mailbox of a register also lets through the mail its owner shared with the person (Shared), and all of it
// when its owner shared the whole mailbox with them (Whole).
type Scope struct {
	All   bool
	Addrs []string // lower case addresses, used when All is false
	// Shared are the keys of the shares that let mail through as well (see Share): the address of the person and
	// ShareEveryone. Only a scope in a mailbox of a register that can hold shares has them.
	Shared []string
	// Whole lets all mail of a mailbox of a register through, the mail that comes later as well, for a person its owner
	// shared the whole mailbox with (see MailboxReader). It is not All: All is the owner, who alone sees what only the owner
	// sees of a message (its Bcc list, its read state), the state of the index, and may share. Only a scope in a mailbox
	// of a register has it.
	Whole     bool
	Mailboxes map[int]Scope // the scope in each mailbox of a register, by number; nil on a page of one mailbox
}

// SeesAll reports whether the scope lets all mail of its mailbox through: the owner's, or the one of a person the owner
// shared the whole mailbox with.
func (s Scope) SeesAll() bool { return s.All || s.Whole }

// ShareEveryone is the key of a share with everybody who signs in.
const ShareEveryone = "*"

// ShareKey is the stored form of the key of a share: a lower case address (ValidAddress), or ShareEveryone. ok is false
// for anything else.
func ShareKey(k string) (key string, ok bool) {
	k = strings.TrimSpace(k)
	if k == ShareEveryone {
		return k, true
	}
	if !ValidAddress(k) {
		return "", false
	}
	return NormalizeAddress(k), true
}

// ShareKeysOf are the keys of the shares that a person with the address sees: theirs, when it is an address, and the
// shares with everybody.
func ShareKeysOf(addr string) []string {
	if k, ok := ShareKey(addr); ok && k != ShareEveryone {
		return []string{k, ShareEveryone}
	}
	return []string{ShareEveryone}
}

// SharedKeys returns the keys of Shared that can match, in the stored form, each once. The condition of a query is made
// from these and from nothing else.
func (s Scope) SharedKeys() []string {
	out := make([]string, 0, len(s.Shared))
	for _, k := range s.Shared {
		if k, ok := ShareKey(k); ok && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// Share is one share of a message: whom its owner let see it, who did it and when.
type Share struct {
	Key string    // a lower case address, or ShareEveryone
	By  string    // the employee code of the person who shared it
	At  time.Time // when
}

// SharedMail is a message that its owner shared, with its shares, for the list of the shares of an owner.
type SharedMail struct {
	ID          int64 // the id on the page (GlobalID)
	Mailbox     int
	Subject     string
	SenderName  string
	SenderEmail string
	ReceivedAt  time.Time
	Shares      []Share // by key
}

// The most a request may share or take back at once: messages, and people.
const (
	MaxShareMessages = 500
	MaxShareKeys     = 50
)

// SharedQuery picks a part of a list of shared messages: those shared under Key (an address, or ShareEveryone; empty: under
// any key), whose subject or sender holds Text (empty: any), from Offset on, at most Limit of them.
type SharedQuery struct {
	Key    string
	Text   string
	Offset int
	Limit  int
}

// SharedPage is a part of a list of shared messages, and how many the whole list holds.
type SharedPage struct {
	Mails []SharedMail
	Total int64
}

// ShareCount is how many messages are shared under a key (an address, or ShareEveryone).
type ShareCount struct {
	Key   string
	Mails int64
}

// MailboxReader is a person the owner of a mailbox of a register shared the whole mailbox with: they see all of its mail,
// the mail that comes later as well (Scope.Whole), but nothing that only the owner sees, and they cannot share it on.
type MailboxReader struct {
	Key string    // the lower case address of the person
	By  string    // the employee code of the person who shared it
	At  time.Time // when
}

// MaxMailboxReaders is how many people the owner may share a mailbox with.
const MaxMailboxReaders = 50

// AllMail is the scope of the owner of the mailbox.
func AllMail() Scope { return Scope{All: true} }

// MailOf is the scope of somebody who may only see the mail they are part of. A text that is not an address (see
// ValidAddress) is left out, so somebody whose account holds a placeholder instead of an address sees nothing.
func MailOf(addrs ...string) Scope {
	s := Scope{}
	for _, a := range addrs {
		if !ValidAddress(a) {
			continue
		}
		if a = NormalizeAddress(a); !slices.Contains(s.Addrs, a) {
			s.Addrs = append(s.Addrs, a)
		}
	}
	return s
}

// Nothing reports whether the scope lets no mail through: it is not all mail and holds no address and no key of a share
// that can match, or, for the mailboxes of a register, it lets nothing through in any of them.
func (s Scope) Nothing() bool {
	if s.Mailboxes != nil {
		for _, m := range s.Mailboxes {
			if m.Mailboxes == nil && !m.Nothing() {
				return false
			}
		}
		return true
	}
	return !s.SeesAll() && len(s.Matchable()) == 0 && len(s.SharedKeys()) == 0
}

// Owns says whether the scope is all mail of the mailbox with the number: on a page of one mailbox (number 0) that is
// All, in a register it is the scope of the owner of that mailbox.
func (s Scope) Owns(number int) bool {
	if s.Mailboxes == nil {
		return number == 0 && s.All
	}
	m, ok := s.Mailboxes[number]
	return ok && m.Mailboxes == nil && m.All
}

// The modes of a mailbox of a register: who, besides its owner, may see its mail.
const (
	MailboxShared  = "shared"  // every signed-in person sees the mail they are part of (as on a page of one mailbox)
	MailboxPrivate = "private" // nobody but the owner
)

// Mailbox is a mailbox of the register of a database: several mailboxes, each in a schema of its own, shown on one page.
type Mailbox struct {
	Number         int    // 1 to MaxMailbox; it is part of the id of every message of the mailbox on such a page
	Schema         string // the schema of its index
	Name           string // how the pages call it
	OwnerEmail     string // auth.owner_email of the maillens that syncs it: the account that sees all of it
	Mode           string // MailboxShared or MailboxPrivate
	AttachmentsDir string // where the pages find its attachment folder; empty: they cannot hand its attachments out
	Host           string // the computer that syncs it
	Version        string // the version of maillens there
	// Shares says that its index can hold shares of single messages (schema version 6 or later). A page reads it from the
	// index, not from the register.
	Shares bool
	// Readers are the people the owner shared the whole mailbox with, by address.
	Readers []MailboxReader
	SeenAt  time.Time
	ModeBy  string // the employee code that set the mode last; empty while it is the mode it was registered with
	ModeAt  time.Time
}

// HasReader says whether the owner shared the whole mailbox with the person with the address. A text that is not an
// address never matches.
func (b Mailbox) HasReader(addr string) bool {
	k, ok := ShareKey(addr)
	if !ok || k == ShareEveryone {
		return false
	}
	for _, r := range b.Readers {
		if r.Key == k {
			return true
		}
	}
	return false
}

// MaxMailbox is the highest number of a mailbox of a register.
const MaxMailbox = 4095

// idBits is how many bits of the id of a message on a page of a register are its id in its index; the bits above them are
// the number of its mailbox. With MaxMailbox (12 bits) every id stays below 2^52, which a browser holds exactly.
const idBits = 40

// MaxLocalID is the highest id in an index that a page of a register can carry.
const MaxLocalID = 1<<idBits - 1

// GlobalID is the id of a message of a mailbox of a register on its page. On a page of one mailbox the id is the id in the
// index, which is GlobalID(0, id).
func GlobalID(number int, id int64) int64 { return int64(number)<<idBits | id }

// SplitID turns an id of a page back into the number of the mailbox and the id in its index (number 0 on a page of one
// mailbox).
func SplitID(g int64) (number int, id int64) { return int(g >> idBits), g & MaxLocalID }

// Matchable returns the addresses of the scope that can match, in the stored form, each once. The condition of a query
// is made from these and from nothing else.
func (s Scope) Matchable() []string {
	out := make([]string, 0, len(s.Addrs))
	for _, a := range s.Addrs {
		if !ValidAddress(a) {
			continue
		}
		if a = NormalizeAddress(a); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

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
	Unread            bool // not read yet in Outlook (the state of the owner of the mailbox)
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

	// Recipients are the recipients of the item with their SMTP addresses, and BccNames is the Bcc list as Outlook shows
	// it (names, joined with "; "). RecipientsRead tells that the item was asked: an item can have no recipients at all,
	// and an item that could not be read has none either, which is not the same.
	Recipients     []Recipient
	BccNames       string
	RecipientsRead bool
}

// Message is one row of the index.
type Message struct {
	ID       int64 // database id, 0 until the message is stored; on a page of a register it carries the number of the mailbox
	StoreKey string
	// Mailbox is the number of the mailbox of a register the message is in (0 on a page of one mailbox), and Own says that
	// the person who asked owns it (all mail of it is theirs): the read state, the Bcc list and the reason a message could
	// not be read are for them only. Only a message that is read for a page has them.
	Mailbox int
	Own     bool
	// Shared says, for the owner, that the message is shared with somebody, and for anybody else, that its owner shared it
	// with them (or with everybody). Only a message that is read for a page of a register has it.
	Shared bool
	Meta
	Content
	BodyTruncated bool
	FetchError    string // not empty when the item could not be read; the body is then empty

	// BccAddrs are the lower case addresses of the Bcc list. Only a message that is read from the index has them; they
	// are for the owner of the mailbox, and a person who is only in the Bcc list of a message sees nobody else's.
	BccAddrs []string

	// HasHTML says that the index holds the HTML of the message (its layout and its pictures); the HTML itself is read
	// with MessageHTML. RecipientList is who the message went to, with names and addresses, as the index keeps it to show
	// (empty until the content pass has read the message); it is not what decides who may see it. Only a message that is
	// read from the index has them.
	HasHTML       bool
	RecipientList []Recipient
}

// People are the lower case addresses that make up who a message is about: the sender and everybody in To, Cc and Bcc,
// each once. It is what a person is matched against to see the message. A message whose recipients were not read has the
// sender only.
func (m Message) People() []string {
	var rs []Recipient
	if m.RecipientsRead {
		rs = m.Recipients
	}
	return AddressesOf(m.SenderEmail, rs).People
}

// RecipientsUpdate is what reading the recipients of a stored message brings: who it is about and the Bcc list.
type RecipientsUpdate struct {
	People   []string // lower case addresses: the sender and every recipient
	BccAddrs []string
	BccNames string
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
	Unread            bool
	SenderEmail       string // empty for a message whose sender had no address when it was read
}

// SenderUpdate gives a stored message the sender address that it lacked. It is for a message that was read before the scan
// knew the address of the sender: the mail that the account itself sent has none in Outlook's table, see
// outlook.Identity.
type SenderUpdate struct {
	ID    int64
	Email string
}

// MetaUpdate changes the cheap fields of a stored message that Outlook changes without touching the text
// (read state, flags and categories move the modification time).
type MetaUpdate struct {
	ID         int64
	FolderPath string
	ModifiedAt time.Time
	Importance int
	Unread     bool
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
	// ItemRule is the rule of the program that made the last complete scan about the items it reads (engine.ItemRule); 0 for
	// the versions before 0.3.4.
	ItemRule int
}

// States of an attachment in the index.
const (
	AttSaved       = "saved"        // the data is in the attachment folder
	AttSkippedType = "skipped_type" // its file type is on the skip list
	AttSkippedSize = "skipped_size" // larger than attachments.max_size_mb
	AttLink        = "link"         // a link to a file elsewhere: the mail holds no data
	AttError       = "error"        // Outlook could not save it, or it could not be stored
)

// PendingMessage is a stored message that a pass over the index still has to do: its attachments are not saved yet, or
// its recipients are not read yet.
type PendingMessage struct {
	ID          int64
	EntryID     string
	SenderEmail string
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

// InlineRow is what the index records about a picture that the HTML of a message shows inside its text.
type InlineRow struct {
	ContentID string // the reference as the HTML writes it, in the form of mailhtml.CIDKey
	Position  int    // the place of the attachment in Outlook's list of the item
	FileName  string
	Size      int64  // the size of the saved file, else the size Outlook reported
	UID       string // <md5>.<type>; empty when the picture was not saved
	MD5       string
	Type      string
	State     string // one of the Att* states
}

// ContentUpdate is what the content pass learns about a stored message: its HTML (empty for a plain text mail, or one
// whose HTML is too large to keep), who it went to, and the pictures its HTML shows.
type ContentUpdate struct {
	HTML           string
	Recipients     []Recipient
	RecipientsRead bool // Recipients is what Outlook said; false keeps what the index has
	Inline         []InlineRow
}

// InlineRef is a picture of a message as the page looks it up: by the reference of the HTML.
type InlineRef struct {
	ContentID string
	UID       string
	Size      int64
}

// MessageHTML is the HTML of a message and the pictures it can show.
type MessageHTML struct {
	HTML   string
	Inline []InlineRef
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

// DuplicateReport says what "maillens dedupe" found in the index, and with -apply did. The same mail is in the index more
// than once when messages have the same Message-ID, the same subject and the same text: a mail that was copied into a .pst,
// or that was delivered twice (a mail that its sender sent to a group that the sender belongs to is in Sent Items and in the
// folder that it was delivered to). All of it is counts, never what a mail says.
type DuplicateReport struct {
	Messages   int64            // messages in the index
	Untouched  int64            // without a Message-ID or a time of delivery: they cannot be matched, and are never touched
	Remove     int64            // copies that go: all but the one message that keeps the mail
	RemoveBy   map[string]int64 // the same, by the store key of the copy
	RemoveSame int64            // of them: copies in the store of the message that keeps the mail (delivered twice)
	HeldBack   int64            // copies that stay for now: the message that would keep the mail is not completely read yet
	NearMisses int64            // mails that share the Message-ID of another mail (another subject or text): never touched
	Lookalikes int64            // no Message-ID, but the sender, time and subject of a message in another store: never touched
	Removed    int64            // what the removal took away (0 unless it was applied)
}

// Twin is an item that the index does not hold, as the sync asks about it: is the same mail in the index already? It is the
// item as the scan lists it and, when the text was read, the text as it would be stored (cut at the limit).
type Twin struct {
	Meta
	Body     string
	WithBody bool // Body is the text of the item; without it only the Message-ID and the subject are compared
}

// SenderReport says what "maillens fixsenders" found: the messages whose sender has no address, and with -apply what it
// did. Outlook records no sender address on most of the mail that the account sent itself, so such a message shows only the
// name of the sender and no picture, and cannot be told from mail of other people. All of it is counts, plus the names that
// the messages that are not the owner's go by (the owner's own console shows them; they are what tells whether the
// assumption that these are the owner's messages holds).
type SenderReport struct {
	Messages   int64            // messages in the index
	NoAddress  int64            // messages whose sender has no address
	ByStore    map[string]int64 // the same, by store key
	OwnName    int64            // of them: the name of the sender is one that the owner's address has in the index
	OtherName  int64            // of them: another name, or none
	OtherNames []NameCount      // the names that are most frequent among those, most frequent first
	Fix        int64            // what the owner's address is given to: the ones with the owner's name, or all of them
	Fixed      int64            // what was changed (0 unless it was applied)
}

// NameCount is a sender name and how many messages have it.
type NameCount struct {
	Name string
	N    int64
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
	Unread      bool      // only messages that are not read yet in Outlook; the caller lets only the owner of the mailbox ask
	Sort        string    // "relevance" (default when there is a query) or "date"
	Limit       int
	Offset      int

	// Scope is the mail the person may see. Its zero value lets nothing through: a search that forgot to say who is
	// asking finds nothing instead of everything.
	Scope Scope

	// Me is the person's own address, in lower case, to say what the person is in each hit (Hit.Role). It is no permission:
	// what the person may see is the scope. Empty for a person without an address, and then no hit has a role.
	Me []string
}

// What the person who asks is in a message (Hit.Role). The first that is true counts: a mail that the person sent to
// themselves is one that they sent.
const (
	RoleSender = "sender" // the person sent it
	RoleTo     = "to"     // the person is in the To list
	RoleCc     = "cc"     // in the Cc list
	RoleBcc    = "bcc"    // in the Bcc list
	RoleNamed  = "named"  // the message is about the person, but the lists of recipients do not say how (they are not read yet)
)

// Hit is one search result.
type Hit struct {
	ID             int64 // on a page of a register it carries the number of the mailbox (see Message.ID)
	Mailbox        int   // the number of the mailbox of a register (0 on a page of one mailbox)
	Own            bool  // the person who asked owns the mailbox of the message
	Shared         bool  // as Message.Shared
	Subject        string
	SenderName     string
	SenderEmail    string
	ReceivedAt     time.Time
	FolderPath     string
	HasAttachments bool
	SizeBytes      int64
	EntryID        string
	Unread         bool
	Role           string // what the person who asked is in the message: one of the Role constants, "" when nothing (or nobody asked)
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
	Hits    []Hit
	HasMore bool
	// Total is how many messages the search has in all, on this page, before it and after it: what the pages are counted
	// from. It counts inside the scope like everything else. A search by relevance ranks the newest matches only
	// (Truncated), so it has at most that many.
	Total     int64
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
	RecipientsPending  int64  // messages whose recipients are not read yet: until they are, people see less mail
	ContentPending     int64  // messages whose layout and pictures are not read yet: until they are, they show as plain text
	Mailbox            string // the mailbox the schema is bound to, empty until the first sync
	Number             int    // the number of the mailbox of a register it describes; 0 on a page of one mailbox
}

// FolderCount is one folder of the index with the number of messages in it.
type FolderCount struct {
	Path  string
	Count int64
}
