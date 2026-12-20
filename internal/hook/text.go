package hook

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"maillens/internal/model"
)

// noticeSubject is what the subject line of a notice looks like (Compose), with whatever another program put in front of it: the
// notice that was forwarded back to this mailbox, or the report that it could not be delivered.
var noticeSubject = regexp.MustCompile(`MailLens: \d+ unread · \d+ 封未读邮件`)

// IsNotice says that a mail with this subject is a notice of this hook, or is about one.
func IsNotice(subject string) bool { return noticeSubject.MatchString(subject) }

// Compose builds the notice for mails that have been unread for at least after: its subject and its text. The words are
// English and Chinese side by side (the person who gets it reads one of them). Nothing of a mail but its sender, its time,
// its subject and, when excerptChars is more than 0, the start of its text goes in; the subject line of the notice itself holds
// a count and nothing else, so the text of a mail never reaches a header.
func Compose(mails []model.NoticeMail, after time.Duration, excerptChars int) (subject, body string) {
	n := len(mails)
	subject = fmt.Sprintf("MailLens: %d unread · %d 封未读邮件", n, n)

	var b strings.Builder
	minutes := int(after.Round(time.Minute) / time.Minute)
	fmt.Fprintf(&b, "Unread for %d minutes or more (Inbox)\n超过 %d 分钟未读（收件箱）\n", minutes, minutes)
	for i, m := range mails {
		fmt.Fprintf(&b, "\n[%d] %s\n", i+1, m.ReceivedAt.Local().Format("2006-01-02 15:04"))
		fmt.Fprintf(&b, "From 发件人: %s\n", sender(m))
		fmt.Fprintf(&b, "Subject 主题: %s\n", oneLine(m.Subject, 300))
		if excerptChars > 0 {
			if text := oneLine(m.Excerpt, excerptChars); text != "" {
				fmt.Fprintf(&b, "Text 正文: %s\n", text)
			}
		}
	}
	return subject, b.String()
}

// sender writes who a mail is from: the name and the address, or the one that there is.
func sender(m model.NoticeMail) string {
	name, addr := oneLine(m.SenderName, 120), oneLine(m.SenderEmail, 200)
	switch {
	case name != "" && addr != "" && !strings.EqualFold(name, addr):
		return name + " <" + addr + ">"
	case addr != "":
		return addr
	case name != "":
		return name
	}
	return "(unknown)"
}

// oneLine makes text from a mail safe to put into a line of the notice: control characters and the characters that reorder
// text (the bidirectional overrides and isolates) become spaces, and so does white space of every kind (strings.Fields takes
// the line and paragraph separators for white space): what is left is one line with single spaces. What is longer than max
// characters is cut and marked with an ellipsis.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r >= '‪' && r <= '‮', r >= '⁦' && r <= '⁩':
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max])) + "…"
	}
	return s
}

// SampleNotice is the mail of "maillens hook -test": it holds no mail of the index, only a few words, so that the settings of
// the mail server can be tried before the notice is switched on.
func SampleNotice(version string) (subject, body string) {
	return "MailLens: test · 测试邮件",
		"This is a test of the notice of unread mail. If you can read it, the settings of smtp and of hooks.unread_notify.to are right.\n" +
			"这是未读邮件通知的测试邮件。能看到它，说明 smtp 和 hooks.unread_notify.to 的设置是对的。\n\n" +
			"maillens " + version + "\n"
}
