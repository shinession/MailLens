package outlook

import (
	"strings"
	"time"
	"unicode/utf8"
)

// A mail folder holds more than mail: meeting requests, cancellations and answers, delivery reports and read receipts,
// recalls, task requests, calendar shares, posts, and whatever a person drags into it (a document, an appointment, a
// contact). All of it is indexed (0.3.4, docs/adr/0001). Outlook gives every kind an object of its own with other members:
// a meeting item has no To, CC and HTMLBody, a report and a document have no Recipients. Reading an item therefore takes a
// member that the object does not have as "nothing there" and not as a failure (isAbsent). The parts of it that need no COM
// are in this file.

// classIs reports whether a message class is prefix or one of its kinds ("IPM.Note" is, and "IPM.Note.SMIME" is a kind of
// it; "IPM.Notes" is not).
func classIs(class, prefix string) bool {
	class, prefix = strings.ToUpper(strings.TrimSpace(class)), strings.ToUpper(prefix)
	return class == prefix || strings.HasPrefix(class, prefix+".")
}

// isMailClass says that an item is a mail. A row without a class is taken for one.
func isMailClass(class string) bool {
	return strings.TrimSpace(class) == "" || classIs(class, "IPM.Note")
}

// isMeetingClass says that an item is about a time and a place: a meeting request, its cancellation, an answer to it, the
// notice that it was forwarded, or an appointment.
func isMeetingClass(class string) bool {
	return classIs(class, "IPM.Schedule.Meeting") || classIs(class, "IPM.Appointment")
}

// isReportClass says that an item is a report of the mail system: not delivered, delivered, read, deleted unread.
func isReportClass(class string) bool { return classIs(class, "REPORT") }

// meeting is when and where a meeting is, as an item says it.
type meeting struct {
	Start, End time.Time // zero when the item does not say
	AllDay     bool
	Where      string
	Repeats    string // Outlook's words for the pattern of a series; empty for a single meeting
}

// header writes the lines that are put in front of the text of a meeting item. Outlook shows them above the text and does not
// have them in it, so without them neither the search nor the notice of unread mail would know when the meeting is. The times
// are in the time zone loc (that of the computer that reads Outlook).
func (m meeting) header(loc *time.Location) string {
	var b strings.Builder
	if !m.Start.IsZero() {
		b.WriteString("When 时间: " + m.when(loc) + "\r\n")
	}
	if s := oneLine(m.Repeats); s != "" {
		b.WriteString("Repeats 重复: " + s + "\r\n")
	}
	if s := oneLine(m.Where); s != "" {
		b.WriteString("Where 地点: " + s + "\r\n")
	}
	if b.Len() > 0 {
		b.WriteString("\r\n")
	}
	return b.String()
}

func (m meeting) when(loc *time.Location) string {
	const day, clock = "2006-01-02", "15:04"
	start, end := m.Start.In(loc), m.End.In(loc)
	if m.AllDay && start.Hour() == 0 && start.Minute() == 0 {
		out := start.Format(day)
		// the end of an all-day meeting is the midnight after its last day
		if last := end.AddDate(0, 0, -1); !m.End.IsZero() && last.After(start) {
			out += " - " + last.Format(day)
		}
		return out + " (all day 全天)"
	}
	out := start.Format(day + " " + clock)
	switch {
	case m.End.IsZero() || !m.End.After(m.Start):
	case start.Format(day) == end.Format(day):
		out += " - " + end.Format(clock)
	default:
		out += " - " + end.Format(day+" "+clock)
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// reportText repairs the text of a report. Outlook gives the Body of some reports as 8 bit text that was taken for UTF-16: two
// letters in one character, which shows as a run of Chinese characters nobody wrote. Text that is mostly ASCII when its
// characters are taken apart into bytes was such a text; every other text is returned as it is (an English text has a zero in
// every second byte, and real Chinese does not fall apart into ASCII).
func reportText(s string) string {
	if s == "" {
		return s
	}
	raw := make([]byte, 0, 2*len(s))
	for _, r := range s {
		if r > 0xFFFF { // a surrogate pair: no text of this kind
			return s
		}
		raw = append(raw, byte(r), byte(r>>8))
	}
	if n := len(raw); raw[n-1] == 0 {
		raw = raw[:n-1] // an odd number of letters
	}
	printable := 0
	for _, c := range raw {
		if c >= 0x20 && c < 0x7F || c == '\r' || c == '\n' || c == '\t' {
			printable++
		}
	}
	if printable*10 < len(raw)*8 {
		return s
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	out := make([]rune, len(raw)) // an 8 bit code page: the letters of Latin-1 are the best guess, the ASCII is right
	for i, c := range raw {
		out[i] = rune(c)
	}
	return string(out)
}
