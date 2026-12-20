package outlook

import (
	"testing"
	"time"

	"maillens/internal/model"
)

func row(over map[int]interface{}) []interface{} {
	v := make([]interface{}, len(tableColumns))
	v[colEntryID] = "00000000ABCD"
	v[colSubject] = "Quarterly report"
	v[colReceived] = time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)
	v[colModified] = time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	v[colSize] = int32(12345)
	v[colSenderName] = "Jane Doe"
	v[colSenderSMTP] = "jane.doe@example.com"
	v[colMessageID] = "<abc@example.com>"
	v[colHasAttach] = true
	v[colImportance] = int32(2)
	v[colTo] = "Me"
	v[colCc] = "Team"
	v[colClass] = "IPM.Note"
	for k, x := range over {
		v[k] = x
	}
	return v
}

func TestMetaFromRowConvertsTheValues(t *testing.T) {
	m, ok := MetaFromRow(row(nil), `box@x.com\Inbox`)
	if !ok {
		t.Fatal("a mail row must be accepted")
	}
	if m.EntryID != "00000000ABCD" || m.Subject != "Quarterly report" || m.SenderEmail != "jane.doe@example.com" ||
		m.SizeBytes != 12345 || m.Importance != 2 || !m.HasAttachments || m.FolderPath != `box@x.com\Inbox` ||
		m.InternetMessageID != "<abc@example.com>" || m.ToNames != "Me" || m.CcNames != "Team" {
		t.Errorf("unexpected meta: %+v", m)
	}
	if !m.ReceivedAt.Equal(time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)) || !m.ModifiedAt.Equal(time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("times: %v %v", m.ReceivedAt, m.ModifiedAt)
	}
}

// Every kind of item of a mail folder is indexed (docs/adr/0001). Until 0.3.3 only IPM.Note was, and a person did not find the
// meeting requests that were in front of them in Outlook.
func TestMetaFromRowTakesEveryKindOfItem(t *testing.T) {
	for _, class := range []string{
		"IPM.Note", "ipm.note.smime", "IPM.Note.Microsoft.Voicemail", "",
		"IPM.Schedule.Meeting.Request", "IPM.Schedule.Meeting.Canceled", "IPM.Schedule.Meeting.Resp.Pos", "IPM.Schedule.Meeting.Notification.Forward",
		"REPORT.IPM.Note.NDR", "REPORT.IPM.Note.IPNRN", "IPM.Outlook.Recall", "IPM.TaskRequest", "IPM.Sharing", "IPM.Document.Excel.Sheet.12",
		"IPM.Post", "IPM.Appointment", "IPM.Contact", "IPM.Something.Nobody.Knows",
	} {
		m, ok := MetaFromRow(row(map[int]interface{}{colClass: class, colFlags: int32(0)}), "f")
		if !ok || m.Subject != "Quarterly report" || !m.Unread {
			t.Errorf("%q: %v %+v", class, ok, m)
		}
	}
	if _, ok := MetaFromRow(row(map[int]interface{}{colEntryID: ""}), "f"); ok {
		t.Error("a row without an entry id cannot be tracked")
	}
	if _, ok := MetaFromRow(make([]interface{}, 3), "f"); ok {
		t.Error("a short row must be rejected, not panic")
	}
}

func TestAnItemThatWasNeverReceivedIsFoundByTheTimeItCameIntoTheFolder(t *testing.T) {
	created := time.Date(2026, 10, 2, 8, 0, 0, 0, time.UTC)
	m, _ := MetaFromRow(row(map[int]interface{}{colClass: "IPM.Document.pdf", colReceived: nil, colCreated: created}), "f")
	if !m.ReceivedAt.Equal(created) {
		t.Errorf("a document: %v", m.ReceivedAt)
	}
	m, _ = MetaFromRow(row(map[int]interface{}{colClass: "IPM.Schedule.Meeting.Request", colCreated: created}), "f")
	if m.ReceivedAt.Equal(created) || m.ReceivedAt.IsZero() {
		t.Errorf("an item that was received keeps its time: %v", m.ReceivedAt)
	}
	// a mail without a time (it was never sent) is stored without one, as before: its rows in the index do not change
	for _, class := range []string{"IPM.Note", "", "IPM.Note.SMIME"} {
		m, _ = MetaFromRow(row(map[int]interface{}{colClass: class, colReceived: nil, colCreated: created}), "f")
		if !m.ReceivedAt.IsZero() {
			t.Errorf("%q: %v", class, m.ReceivedAt)
		}
	}
}

func TestSenderAddressFallsBackAndDropsExchangeNames(t *testing.T) {
	m, _ := MetaFromRow(row(map[int]interface{}{colSenderSMTP: nil, colSenderEmail: "bob@corp.example"}), "f")
	if m.SenderEmail != "bob@corp.example" {
		t.Errorf("fallback address %q", m.SenderEmail)
	}
	m, _ = MetaFromRow(row(map[int]interface{}{colSenderSMTP: "", colSenderEmail: "/O=EXCHANGELABS/OU=X/CN=RECIPIENTS/CN=abc"}), "f")
	if m.SenderEmail != "" {
		t.Errorf("an Exchange distinguished name is not an address: %q", m.SenderEmail)
	}
}

// The account's own sent mail has an Exchange address as its sender and no SMTP address (what a real Outlook gives for the
// copies in Sent Items). The address is filled in from the account, and only for the account's own Exchange address.
func TestTheAccountsOwnSentMailGetsTheAccountsAddress(t *testing.T) {
	const dn = "/o=ExchangeLabs/ou=Exchange Administrative Group (FYDIBOHF23SPDLT)/cn=Recipients/cn=0123abcd-jane"
	me := Identity{DN: dn, SMTP: "jane.doe@example.com"}
	own := func(smtp, plain interface{}) []interface{} {
		return row(map[int]interface{}{colSenderSMTP: smtp, colSenderEmail: plain})
	}
	cases := []struct {
		name string
		vals []interface{}
		id   Identity
		want string
	}{
		{"own Exchange address, no SMTP address", own(nil, dn), me, "jane.doe@example.com"},
		{"empty SMTP address", own("", dn), me, "jane.doe@example.com"},
		{"the case of an Exchange address is not the same everywhere", own(nil, "/O=EXCHANGELABS/OU=EXCHANGE ADMINISTRATIVE GROUP (FYDIBOHF23SPDLT)/CN=RECIPIENTS/CN=0123ABCD-JANE"), me, "jane.doe@example.com"},
		{"somebody else's Exchange address", own(nil, "/o=ExchangeLabs/ou=Exchange Administrative Group (FYDIBOHF23SPDLT)/cn=Recipients/cn=9999-bob"), me, ""},
		{"the SMTP address of the item wins", own("bob@corp.example", dn), me, "bob@corp.example"},
		{"a plain SMTP sender address wins", own(nil, "carol@corp.example"), me, "carol@corp.example"},
		{"nothing is known about the account", own(nil, dn), Identity{}, ""},
		{"only the Exchange address of the account is known", own(nil, dn), Identity{DN: dn}, ""},
		{"only the SMTP address of the account is known", own(nil, dn), Identity{SMTP: "jane.doe@example.com"}, ""},
		{"no sender address at all does not match an account without an Exchange address", own(nil, nil), Identity{SMTP: "jane.doe@example.com"}, ""},
		{"no sender address at all", own(nil, nil), me, ""},
		{"a blank sender address", own("  ", "  "), me, ""},
	}
	for _, c := range cases {
		m, ok := MetaFromRowAs(c.vals, "f", c.id)
		if !ok {
			t.Fatalf("%s: the row was not taken", c.name)
		}
		if m.SenderEmail != c.want {
			t.Errorf("%s: sender address %q, want %q", c.name, m.SenderEmail, c.want)
		}
	}
	// without an identity the conversion is what it was: the Exchange address gives nothing
	if m, _ := MetaFromRow(own(nil, dn), "f"); m.SenderEmail != "" {
		t.Errorf("MetaFromRow knows nobody, got %q", m.SenderEmail)
	}
}

func TestImportanceIsClamped(t *testing.T) {
	m, _ := MetaFromRow(row(map[int]interface{}{colImportance: int32(7)}), "f")
	if m.Importance != 1 {
		t.Errorf("importance %d", m.Importance)
	}
	m, _ = MetaFromRow(row(map[int]interface{}{colImportance: nil}), "f")
	if m.Importance != 1 {
		t.Errorf("a missing importance is normal, got %d", m.Importance)
	}
	m, _ = MetaFromRow(row(map[int]interface{}{colImportance: int32(0)}), "f")
	if m.Importance != 0 {
		t.Errorf("low importance must stay low, got %d", m.Importance)
	}
}

func TestAsTimeHandlesNoneAndOLEDates(t *testing.T) {
	if got := asTime(time.Date(4501, 1, 1, 0, 0, 0, 0, time.UTC)); !got.IsZero() {
		t.Errorf("the year 4501 means no date, got %v", got)
	}
	if got := asTime(nil); !got.IsZero() {
		t.Errorf("nil: %v", got)
	}
	// 45658 is 2025-01-01, so 46000.5 days after 1899-12-30 is day 343 of 2025: 2025-12-09 12:00
	want := time.Date(2025, 12, 9, 12, 0, 0, 0, time.UTC)
	if got := asTime(46000.5); !got.Equal(want) {
		t.Errorf("OLE date: got %v want %v", got, want)
	}
}

func TestClassifyStoreKeepsTheMailboxAndPSTFilesOnly(t *testing.T) {
	cases := []struct {
		typ  int
		path string
		kind string
		ok   bool
	}{
		{0, `C:\Users\x\AppData\Local\Microsoft\Outlook\x.ost`, "mailbox", true},
		{3, `D:\Mail\archive.pst`, "pst", true},
		{3, `D:\Mail\ARCHIVE.PST`, "pst", true},
		{3, `C:\Users\x\imap.ost`, "", false}, // an IMAP cache
		{1, ``, "", false},                    // shared mailbox or online archive
		{2, ``, "", false},                    // public folders
	}
	for _, c := range cases {
		kind, ok := ClassifyStore(c.typ, c.path)
		if kind != c.kind || ok != c.ok {
			t.Errorf("type %d %q: got %q %v, want %q %v", c.typ, c.path, kind, ok, c.kind, c.ok)
		}
	}
}

func TestStoreKeyIsStableAndCaseInsensitive(t *testing.T) {
	if StoreKey("pst", "Archive", `D:\Mail\Archive.PST`) != `pst:d:\mail\archive.pst` {
		t.Error("a pst is keyed by its path")
	}
	if StoreKey("mailbox", " Jane.Doe@Example.com ", "") != "mailbox:jane.doe@example.com" {
		t.Error("a mailbox is keyed by its name")
	}
}

func TestRelFolderPath(t *testing.T) {
	if got := RelFolderPath(`\\jane@x.com\Inbox\Reports`); got != `jane@x.com\Inbox\Reports` {
		t.Errorf("got %q", got)
	}
	if got := RelFolderPath(`Inbox`); got != "Inbox" {
		t.Errorf("got %q", got)
	}
}

func TestExcludedFolders(t *testing.T) {
	for _, n := range []string{"Sync Issues", "RSS Feeds", "conversation history", "Search Folders", " Team Chat ", "Junk E-mail", "对话历史记录"} {
		if !ExcludedByName(n) {
			t.Errorf("%q must be excluded", n)
		}
	}
	for _, n := range []string{"Inbox", "Sent Items", "Archive"} {
		if ExcludedByName(n) {
			t.Errorf("%q must not be excluded", n)
		}
	}
	pats := []string{"Newsletters", `Inbox\Alerts`}
	in := map[string]bool{
		`box@x.com\Inbox\Newsletters`:        true, // by name
		`box@x.com\Projects\newsletters`:     true, // by name, anywhere, case insensitive
		`box@x.com\Inbox\Alerts`:             true, // by path below the store
		`box@x.com\Inbox\Alerts\Critical`:    true, // below an excluded path
		`box@x.com\Inbox`:                    false,
		`box@x.com\Other\Alerts`:             false, // only Inbox\Alerts was named
		`box@x.com\Inbox\Alerts and Alarms`:  false, // a longer name is another folder
		`box@x.com\Inbox\Newsletters Weekly`: false,
	}
	for path, want := range in {
		if got := ExcludedByConfig(path, pats); got != want {
			t.Errorf("%s: got %v want %v", path, got, want)
		}
	}
	if ExcludedByConfig(`box@x.com\Inbox`, nil) {
		t.Error("no patterns exclude nothing")
	}
}

func TestJoinAttachmentNames(t *testing.T) {
	got := JoinAttachmentNames([]string{"report.pdf", "image001.png", "Report.PDF", " ", "data.xlsx", "image.png", "IMAGE002.JPG"})
	if want := "report.pdf; data.xlsx; image.png"; got != want {
		t.Errorf("got %q, want %q (signature pictures, repeats and blanks are dropped)", got, want)
	}
	if JoinAttachmentNames(nil) != "" {
		t.Error("no names, no text")
	}
}

// The filter of the scan for changes was checked against a real Outlook (TestOutlookScanForChangesFilter): UTC, whole
// seconds, strictly after. This keeps its text from drifting.
func TestModifiedFilterIsDASLInUTC(t *testing.T) {
	plus8 := time.FixedZone("UTC+8", 8*3600)
	got := ModifiedFilter(time.Date(2026, 12, 2, 4, 5, 6, 700, plus8))
	want := `@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > '2026-12-01 20:05:06'`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if ModifiedFilter(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) != `@SQL="http://schemas.microsoft.com/mapi/proptag/0x30080040" > '2026-01-02 03:04:05'` {
		t.Error("a time that is in UTC already stays as it is")
	}
}

func TestIsInlineImageName(t *testing.T) {
	for name, want := range map[string]bool{
		"image001.png": true, "IMAGE002.JPG": true, " image010.gif ": true, "image123.jpeg": true, "image001.bmp": true,
		"image.png": false, "image0001.png": false, "image01.png": false, "photo001.png": false, "image001.pdf": false, "": false,
	} {
		if got := IsInlineImageName(name); got != want {
			t.Errorf("IsInlineImageName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestSMTPAddressAcceptsTheFormsAnAddressComesIn(t *testing.T) {
	for in, want := range map[string]string{
		"jane.doe@example.com":               "jane.doe@example.com",
		"  Jane.Doe@Example.COM  ":           "jane.doe@example.com",
		`"Doe, Jane" <Jane.Doe@Example.com>`: "jane.doe@example.com",
		"Jane Doe <jane@example.com>":        "jane@example.com",
		"SMTP:jane@example.com":              "jane@example.com",
		"smtp:Jane@Example.com":              "jane@example.com",
		"jane+tag@mail.example.co.uk":        "jane+tag@mail.example.co.uk",
		"o'brien@example.com":                "o'brien@example.com",
		"李雷@例子.中国":                           "李雷@例子.中国",
		"user@localhost":                     "user@localhost",
		"jane@example.com>":                  "",
	} {
		got := SMTPAddress(in)
		if got != want {
			t.Errorf("SMTPAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSMTPAddressRefusesWhatIsNoAddress(t *testing.T) {
	for _, in := range []string{
		"", "   ", "Jane Doe", "jane", "@example.com", "jane@", "jane@@example.com", "a@b@example.com", "jane@.example.com", "jane@example.com.",
		"jane doe@example.com", "jane@exa mple.com", "jane@example.com;ben@example.com", "jane@example.com, ben@example.com",
		// an Exchange distinguished name, which is what Outlook gives for a person of the company
		"/O=EXCHANGELABS/OU=EXCHANGE ADMINISTRATIVE GROUP (FYDIBOHF23SPDLT)/CN=RECIPIENTS/CN=0123456789abcdef-jane",
		"/o=corp/ou=first/cn=recipients/cn=jane@example.com",
		"EX:/o=corp/cn=jane",
		`jane"@example.com`, "(jane)@example.com",
	} {
		if got := SMTPAddress(in); got != "" {
			t.Errorf("SMTPAddress(%q) = %q, want none", in, got)
		}
	}
}

func TestRecipientFromValues(t *testing.T) {
	r, ok := RecipientFromValues(2, "  Ben Roe ", "Ben.Roe@Example.com", false)
	if !ok || r.Kind != model.RcptCc || r.Name != "Ben Roe" || r.Address != "ben.roe@example.com" {
		t.Errorf("%+v %v", r, ok)
	}
	// a name that never resolved is kept, without an address: nobody can be matched to it
	r, ok = RecipientFromValues(1, "Somebody", "/O=CORP/CN=RECIPIENTS/CN=SOMEBODY", false)
	if !ok || r.Name != "Somebody" || r.Address != "" {
		t.Errorf("%+v %v", r, ok)
	}
	for _, kind := range []int64{0, 4, -1, 99} {
		if _, ok := RecipientFromValues(kind, "X", "x@example.com", false); ok {
			t.Errorf("kind %d is none of To, Cc and Bcc", kind)
		}
	}
}

func TestBccNamesAreTheNamesOfTheBccRecipientsOnly(t *testing.T) {
	rs := []model.Recipient{
		{Kind: model.RcptTo, Name: "Una"}, {Kind: model.RcptBcc, Name: "Cleo"}, {Kind: model.RcptCc, Name: "Ben"},
		{Kind: model.RcptBcc, Name: ""}, {Kind: model.RcptBcc, Name: "Dan"},
	}
	if got := BccNames(rs); got != "Cleo; Dan" {
		t.Errorf("%q", got)
	}
	if BccNames(nil) != "" {
		t.Error("no recipients, no Bcc list")
	}
}

// The read state is bit 0 of PR_MESSAGE_FLAGS (MSGFLAG_READ). A row without flags, or with something that is not a number,
// is taken for read: a mail is never called unread by a guess.
func TestUnreadIsBitZeroOfTheMessageFlags(t *testing.T) {
	for _, c := range []struct {
		flags  interface{}
		unread bool
	}{
		{int32(0), true}, {int32(1), false}, {int32(0x10), true}, {int32(0x11), false}, {int32(0x20 | 0x01), false},
		{int64(0), true}, {int64(1), false}, {nil, false}, {"1", false}, {"", false}, {true, false}, {float64(0), false},
	} {
		if got := isUnread(c.flags); got != c.unread {
			t.Errorf("%#v: unread %v, want %v", c.flags, got, c.unread)
		}
		m, ok := MetaFromRow(row(map[int]interface{}{colFlags: c.flags}), "f")
		if !ok || m.Unread != c.unread {
			t.Errorf("%#v: the row says %v", c.flags, m.Unread)
		}
	}
	if m, _ := MetaFromRow(row(nil), "f"); m.Unread {
		t.Error("a row that has no flags is read")
	}
}

// The notice of unread mail asks Outlook about one item, and there "no flags" is not "read": a mail whose state is not known is
// neither told about nor taken for read.
func TestTheFlagsOfOneItemSayWhetherTheStateIsKnown(t *testing.T) {
	for _, c := range []struct {
		flags         interface{}
		unread, known bool
	}{
		{int32(0), true, true}, {int32(1), false, true}, {int32(0x10), true, true}, {int32(0x11), false, true}, {int32(3), false, true},
		{int64(0), true, true}, {int64(1), false, true},
		{nil, false, false}, {"1", false, false}, {"", false, false}, {true, false, false}, {float64(0), false, false}, {int16(0), false, false},
	} {
		unread, known := flagsUnread(c.flags)
		if unread != c.unread || known != c.known {
			t.Errorf("%#v: unread %v known %v, want %v %v", c.flags, unread, known, c.unread, c.known)
		}
		if isUnread(c.flags) != unread {
			t.Errorf("%#v: the scan and the check of one item must agree", c.flags)
		}
	}
}
