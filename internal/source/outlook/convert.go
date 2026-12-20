// Package outlook reads the local Outlook through COM. The COM calls are in com_windows.go and source_windows.go; this
// file holds the parts that need no COM and are tested on their own: the columns of the bulk table, the conversion of
// a table row, the choice of the stores and folders.
package outlook

import (
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"maillens/internal/model"
)

// tableColumns are the columns of the bulk table (Folder.GetTable) in the order of the values of a row. The names are
// DASL property names; PR_* values are MAPI property tags. Outlook refuses a whole scan for one name it does not
// know, and some names that look right are unknown ("urn:schemas:httpmail:datelastmodified" and
// "urn:schemas:httpmail:senderemail" are), so a new column has to be tried against a real Outlook.
var tableColumns = []string{
	"EntryID",
	"urn:schemas:httpmail:subject",
	"urn:schemas:httpmail:datereceived",
	"http://schemas.microsoft.com/mapi/proptag/0x30080040", // PR_LAST_MODIFICATION_TIME
	"http://schemas.microsoft.com/mapi/proptag/0x0E080003", // PR_MESSAGE_SIZE
	"urn:schemas:httpmail:sendername",
	"http://schemas.microsoft.com/mapi/proptag/0x5D01001F", // PR_SENDER_SMTP_ADDRESS, the address even for Exchange senders
	"http://schemas.microsoft.com/mapi/proptag/0x0C1F001F", // PR_SENDER_EMAIL_ADDRESS
	"http://schemas.microsoft.com/mapi/proptag/0x1035001F", // PR_INTERNET_MESSAGE_ID
	"urn:schemas:httpmail:hasattachment",
	"urn:schemas:httpmail:importance",
	"urn:schemas:httpmail:displayto",
	"urn:schemas:httpmail:displaycc",
	"http://schemas.microsoft.com/mapi/proptag/0x001A001F", // PR_MESSAGE_CLASS
	"http://schemas.microsoft.com/mapi/proptag/0x0E070003", // PR_MESSAGE_FLAGS: bit 0 is MSGFLAG_READ
	"http://schemas.microsoft.com/mapi/proptag/0x30070040", // PR_CREATION_TIME
}

const (
	colEntryID = iota
	colSubject
	colReceived
	colModified
	colSize
	colSenderName
	colSenderSMTP
	colSenderEmail
	colMessageID
	colHasAttach
	colImportance
	colTo
	colCc
	colClass
	colFlags
	colCreated
)

// ErrUnavailable marks a failure to connect to Outlook: it is not running, or it runs at another privilege level than
// this program. It is the normal state of a machine on which Outlook is closed, which the background sync waits out.
var ErrUnavailable = errors.New("cannot connect to Outlook")

// modifiedProp is the property the scan for changes filters on: PR_LAST_MODIFICATION_TIME.
const modifiedProp = "http://schemas.microsoft.com/mapi/proptag/0x30080040"

// ModifiedFilter is the filter of Folder.GetTable that keeps the items modified after t. It is DASL; the time is
// written in UTC, the way the table reports its times.
func ModifiedFilter(t time.Time) string {
	return `@SQL="` + modifiedProp + `" > '` + t.UTC().Format("2006-01-02 15:04:05") + `'`
}

// Identity is the account that runs the Outlook that is read: its Exchange address (the distinguished name, /O=.../CN=...)
// and its SMTP address. Outlook does not record the SMTP address of the sender on most of the items that the account sent
// itself (the copies in Sent Items), only the Exchange address, and that one is the account's own. The zero Identity knows
// nothing, and then such a sender stays without an address.
type Identity struct {
	DN   string
	SMTP string
}

// Known says that the identity can fill in the sender address of the account's own items.
func (id Identity) Known() bool {
	return strings.TrimSpace(id.DN) != "" && strings.Contains(id.SMTP, "@")
}

// senderAddress is the SMTP address of the sender of a table row: the SMTP address property, else the plain sender address
// when that is an SMTP address, else the address of the account when the sender's Exchange address is the account's own. An
// Exchange address of somebody else is useless for searching and gives none.
func senderAddress(smtpProp, plain string, me Identity) string {
	smtpProp, plain = strings.TrimSpace(smtpProp), strings.TrimSpace(plain)
	if strings.Contains(smtpProp, "@") {
		return smtpProp
	}
	if strings.Contains(plain, "@") {
		return plain
	}
	if plain != "" && me.Known() && strings.EqualFold(plain, strings.TrimSpace(me.DN)) {
		return strings.TrimSpace(me.SMTP)
	}
	return ""
}

// MetaFromRow turns the values of one table row into a Meta, whatever kind of item the row is (items.go). ok is false for a row
// without an entry id, which nothing could be asked about. The table returns times in UTC.
func MetaFromRow(vals []interface{}, folderPath string) (model.Meta, bool) {
	return MetaFromRowAs(vals, folderPath, Identity{})
}

// MetaFromRowAs is MetaFromRow for a mailbox of the account me: the sender address of the items that the account sent is
// filled in (see Identity).
func MetaFromRowAs(vals []interface{}, folderPath string, me Identity) (model.Meta, bool) {
	if len(vals) < len(tableColumns) {
		return model.Meta{}, false
	}
	id := strings.TrimSpace(asString(vals[colEntryID]))
	if id == "" {
		return model.Meta{}, false
	}
	// The SMTP address property is empty for some items; the plain sender address is then an Exchange distinguished
	// name (/O=.../CN=...) that is useless for searching, unless it is the account's own (senderAddress).
	email := senderAddress(asString(vals[colSenderSMTP]), asString(vals[colSenderEmail]), me)
	received := asTime(vals[colReceived])
	if received.IsZero() && !isMailClass(asString(vals[colClass])) {
		// A document that was dragged into the folder was never received: the time it came into the folder is the one it can be
		// found by. A mail without a time (it was never sent) stays without one.
		received = asTime(vals[colCreated])
	}
	imp := 1 // normal, also when the table has no value
	if vals[colImportance] != nil {
		if n := int(asInt64(vals[colImportance])); n >= 0 && n <= 2 {
			imp = n
		}
	}
	return model.Meta{
		EntryID:           id,
		FolderPath:        folderPath,
		InternetMessageID: strings.TrimSpace(asString(vals[colMessageID])),
		Subject:           asString(vals[colSubject]),
		SenderName:        asString(vals[colSenderName]),
		SenderEmail:       email,
		ToNames:           asString(vals[colTo]),
		CcNames:           asString(vals[colCc]),
		ReceivedAt:        received,
		ModifiedAt:        asTime(vals[colModified]),
		SizeBytes:         asInt64(vals[colSize]),
		Importance:        imp,
		HasAttachments:    asBool(vals[colHasAttach]),
		Unread:            isUnread(vals[colFlags]),
	}, true
}

// msgFlagRead is MSGFLAG_READ, the bit of PR_MESSAGE_FLAGS that says that a message was read.
const msgFlagRead = 1

// isUnread reads the flags of a message. The flags are used and not the boolean property of the read state because the
// table gives a value for them in every kind of store (the read state, asked for by its own property, comes back empty for
// every row); a row without flags is taken for read, so that a mail is never shown as unread by a guess.
func isUnread(flags interface{}) bool {
	unread, _ := flagsUnread(flags)
	return unread
}

// flagsUnread is isUnread that also says whether the flags could be read at all: the notice of unread mail asks Outlook
// about one message, and there "no flags" must not be taken for "read" (a mail that is not known to be unread is not told
// about, and one whose state is not known is left for the next try).
func flagsUnread(flags interface{}) (unread, known bool) {
	switch x := flags.(type) {
	case int32:
		return x&msgFlagRead == 0, true
	case int64:
		return x&msgFlagRead == 0, true
	}
	return false, false // no flags, or flags of a kind that was not seen: not a reason to call a mail unread
}

func asString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt64(v interface{}) int64 {
	switch x := v.(type) {
	case int32:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case int16:
		return int64(x)
	case int8:
		return int64(x)
	case uint32:
		return int64(x)
	case uint16:
		return int64(x)
	case uint8:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case float32:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
}

func asBool(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int32:
		return x != 0
	case int64:
		return x != 0
	}
	return false
}

// asTime converts a time value of the table. Outlook uses the year 4501 for "no date".
func asTime(v interface{}) time.Time {
	switch x := v.(type) {
	case time.Time:
		if x.IsZero() || x.Year() < 1900 || x.Year() >= 4000 {
			return time.Time{}
		}
		return x.UTC()
	case float64: // an OLE automation date: days since 1899-12-30
		if x < 1 || x > admaxOLE {
			return time.Time{}
		}
		days := math.Floor(x)
		frac := x - days
		base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
		return base.AddDate(0, 0, int(days)).Add(time.Duration(frac * float64(24*time.Hour))).Round(time.Second)
	}
	return time.Time{}
}

// admaxOLE is the OLE automation date of the year 4000, from which a date means "none".
const admaxOLE = 745000

// ---- recipients ----

// SMTPAddress returns the lower case SMTP address that Outlook gives for a person, or "" when the text is no such
// address: an Exchange distinguished name (/o=.../cn=...), a name that never resolved, or anything with spaces in it. It
// accepts the forms an address comes in: bare, in angle brackets after a name, or as a proxy address (SMTP:jane@x).
func SMTPAddress(s string) string {
	s = strings.TrimSpace(s)
	if i, j := strings.LastIndex(s, "<"), strings.LastIndex(s, ">"); i >= 0 && j > i {
		s = strings.TrimSpace(s[i+1 : j])
	}
	s = strings.ToLower(s)
	s = strings.TrimPrefix(s, "smtp:")
	if s == "" || strings.HasPrefix(s, "/") || strings.ContainsAny(s, " \t\r\n,;\"<>()[]\\") || strings.Count(s, "@") != 1 {
		return ""
	}
	local, domain, _ := strings.Cut(s, "@")
	if local == "" || domain == "" || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return ""
	}
	return s
}

// RecipientFromValues builds a recipient from what Outlook says about one entry of the recipient list: its type (1 To,
// 2 Cc, 3 Bcc), its display name and the address that was found for it. ok is false for an entry that is none of the three
// kinds. The address is empty when it is no SMTP address, which means nobody can be matched to it.
//
// The same numbers mean something else for a meeting: 0 is the organizer, 1 a required and 2 an optional person, and 3 a
// resource (a room), which everybody sees. A room is therefore listed under Cc: as Bcc only the owner would see it.
func RecipientFromValues(kind int64, name, address string, ofMeeting bool) (model.Recipient, bool) {
	if ofMeeting {
		switch kind {
		case 0:
			kind = model.RcptTo
		case 3:
			kind = model.RcptCc
		}
	}
	if kind < model.RcptTo || kind > model.RcptBcc {
		return model.Recipient{}, false
	}
	return model.Recipient{Kind: int(kind), Name: strings.TrimSpace(name), Address: SMTPAddress(address)}, true
}

// BccNames joins the display names of the Bcc recipients with "; ", the way Outlook shows a list.
func BccNames(rs []model.Recipient) string {
	var names []string
	for _, r := range rs {
		if r.Kind == model.RcptBcc && r.Name != "" {
			names = append(names, r.Name)
		}
	}
	return strings.Join(names, "; ")
}

// ---- stores ----

// ClassifyStore decides whether a store is indexed and what kind it is. exchangeType is Outlook's
// OlExchangeStoreType: 0 primary mailbox, 1 another mailbox (a shared mailbox or the online archive), 2 public
// folders, 3 not Exchange. Only the primary mailbox and data files (.pst) are indexed.
func ClassifyStore(exchangeType int, filePath string) (kind string, ok bool) {
	switch exchangeType {
	case 0:
		return "mailbox", true
	case 3:
		if strings.EqualFold(filepath.Ext(strings.TrimSpace(filePath)), ".pst") {
			return "pst", true
		}
	}
	return "", false
}

// StoreKey is the stable key of a store in the database: the mailbox name, or the path of the .pst file.
func StoreKey(kind, displayName, filePath string) string {
	if kind == "pst" {
		return "pst:" + strings.ToLower(strings.TrimSpace(filePath))
	}
	return kind + ":" + strings.ToLower(strings.TrimSpace(displayName))
}

// ---- folders ----

// RelFolderPath removes the leading "\\" of an Outlook folder path ("\\name\Inbox" becomes "name\Inbox").
func RelFolderPath(p string) string {
	return strings.TrimPrefix(p, `\\`)
}

// neverIndexedDefaultFolders are the OlDefaultFolders of a store that are never indexed. Asking Outlook for them
// finds them whatever the language of its user interface calls them.
var neverIndexedDefaultFolders = []int{
	3,  // Deleted Items
	4,  // Outbox
	16, // Drafts
	19, // Conflicts
	20, // Sync Issues
	21, // Local Failures
	22, // Server Failures
	23, // Junk E-mail
	25, // RSS Feeds
}

// alwaysExcludedNames are folders that hold no mail worth searching: system folders, sync logs, search folders and
// the Teams chat copies. Names only match the language they are written in, so this list backs up
// neverIndexedDefaultFolders and the skipping of hidden folders. Conversation History has no default folder constant
// and is not hidden, which is why its localised name is here; junk folders that a .pst brought from another program
// are not the default one of their store.
var alwaysExcludedNames = map[string]bool{
	"sync issues": true, "conflicts": true, "local failures": true, "server failures": true,
	"rss feeds": true, "conversation history": true, "search folders": true, "yammer root": true,
	"quick step settings": true, "suggested contacts": true, "recipient cache": true, "files": true,
	"externalcontacts": true, "personmetadata": true, "team chat": true, "social activity notifications": true,
	"junk e-mail": true, "junk email": true,
	"对话历史记录": true, // Conversation History
}

// ExcludedByName reports whether a folder name is one of the always excluded system folders.
func ExcludedByName(name string) bool {
	return alwaysExcludedNames[strings.ToLower(strings.TrimSpace(name))]
}

// ExcludedByConfig reports whether the exclude_folders setting leaves a folder out. rel is the folder path as Outlook
// writes it, starting with the store name. A pattern matches a folder by its name wherever it is, or by its path
// below the store ("Inbox\Newsletters"); everything below a matching folder is left out as well.
func ExcludedByConfig(rel string, patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	within := rel
	if i := strings.Index(rel, `\`); i >= 0 {
		within = rel[i+1:]
	}
	name := rel[strings.LastIndex(rel, `\`)+1:]
	lowWithin := strings.ToLower(within)
	for _, p := range patterns {
		p = strings.Trim(strings.TrimSpace(p), `\`)
		if p == "" {
			continue
		}
		lp := strings.ToLower(p)
		if strings.EqualFold(name, p) || lowWithin == lp || strings.ToLower(rel) == lp || strings.HasPrefix(lowWithin, lp+`\`) {
			return true
		}
	}
	return false
}

// inlineImageRe matches the numbered pictures Outlook adds for signatures and pasted images.
var inlineImageRe = regexp.MustCompile(`(?i)^image\d{3}\.(png|jpe?g|gif|bmp)$`)

// IsInlineImageName reports whether an attachment name is one of the numbered pictures of signatures and pasted images
// (image001.png). They belong to the text of a mail, not to its attachments.
func IsInlineImageName(name string) bool { return inlineImageRe.MatchString(strings.TrimSpace(name)) }

// JoinAttachmentNames joins attachment file names with "; ", leaving out empty names, signature pictures and
// repeats.
func JoinAttachmentNames(names []string) string {
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || IsInlineImageName(n) {
			continue
		}
		k := strings.ToLower(n)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
	}
	return strings.Join(out, "; ")
}
