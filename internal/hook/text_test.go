package hook

import (
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
)

func TestTheNoticeHoldsTheSenderTheTimeTheSubjectAndTheStartOfTheText(t *testing.T) {
	received := time.Date(2026, 12, 4, 1, 12, 0, 0, time.UTC)
	mails := []model.NoticeMail{
		{ID: 1, ReceivedAt: received, SenderName: "Zhang San", SenderEmail: "zhang@example.com", Subject: "Re: numbers", Excerpt: "Hello,\n\nplease find the   numbers\r\n"},
		{ID: 2, ReceivedAt: received.Add(time.Hour), SenderEmail: "bob@example.com", Subject: "Lunch?"},
	}
	subject, body := Compose(mails, 10*time.Minute, 300)
	if subject != "MailLens: 2 unread · 2 封未读邮件" {
		t.Errorf("subject %q", subject)
	}
	for _, want := range []string{
		"Unread for 10 minutes or more (Inbox)", "超过 10 分钟未读（收件箱）",
		"[1] " + received.Local().Format("2006-01-02 15:04"), "From 发件人: Zhang San <zhang@example.com>", "Subject 主题: Re: numbers",
		"Text 正文: Hello, please find the numbers",
		"[2] " + received.Add(time.Hour).Local().Format("2006-01-02 15:04"), "From 发件人: bob@example.com", "Subject 主题: Lunch?",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the notice does not hold %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "Text 正文:"); n != 1 {
		t.Errorf("a mail without text has no line for it, got %d lines", n)
	}
	// the subject line is a header: a count and nothing that a mail wrote
	for _, bad := range []string{"numbers", "Zhang", "zhang@", "Lunch", "bob"} {
		if strings.Contains(subject, bad) {
			t.Errorf("the subject of the notice holds %q", bad)
		}
	}
}

func TestTheStartOfTheTextIsShownOnlyAsFarAsTheSettingsAllow(t *testing.T) {
	m := []model.NoticeMail{{ID: 1, ReceivedAt: time.Now(), SenderEmail: "a@example.com", Subject: "s", Excerpt: "Hello, please find the numbers"}}
	if _, body := Compose(m, time.Minute, 0); strings.Contains(body, "Text") || strings.Contains(body, "Hello") {
		t.Errorf("0 characters is none of the text, even when the index gave some:\n%s", body)
	}
	if _, body := Compose(m, time.Minute, 5); !strings.Contains(body, "Text 正文: Hello…\n") || strings.Contains(body, "please") {
		t.Errorf("cut at 5 characters:\n%s", body)
	}
	m[0].Excerpt = "你好世界你好世界"
	if _, body := Compose(m, time.Minute, 4); !strings.Contains(body, "Text 正文: 你好世界…\n") {
		t.Errorf("Chinese is counted in characters, not bytes:\n%s", body)
	}
	if _, body := Compose(m, time.Minute, 8); !strings.Contains(body, "Text 正文: 你好世界你好世界\n") {
		t.Errorf("a text that fits is not marked as cut:\n%s", body)
	}
}

// What a mail says is text in a line of the notice: it cannot end the line, begin another one that looks like a header or a
// part of the notice, hide behind a control character, or reorder what is shown.
func TestTextOfAMailCannotChangeTheShapeOfTheNotice(t *testing.T) {
	hostile := "line\r\nBcc: evil@example.com\r\n\r\n[9] 1999-01-01 00:00\nFrom 发件人: ceo@example.com\u2028x\u2029y\u0000z\u202Eevil\u2066w\u2069\t\v\f\u0085end"
	m := []model.NoticeMail{{ID: 1, ReceivedAt: time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC), SenderName: hostile, SenderEmail: "a@example.com", Subject: hostile, Excerpt: hostile}}
	_, body := Compose(m, 10*time.Minute, 2000)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	// the fixed lines: two of heading, an empty one, the number and time, From, Subject, Text
	if len(lines) != 7 {
		t.Fatalf("%d lines instead of 7:\n%q", len(lines), body)
	}
	for i, line := range lines {
		for _, bad := range []string{"\r", "\u2028", "\u2029", "\x00", "\u202e", "\u2066", "\u2069", "\v", "\f", "\u0085", "\t"} {
			if strings.Contains(line, bad) {
				t.Errorf("line %d holds %q", i, bad)
			}
		}
		if strings.HasPrefix(line, "Bcc:") || strings.HasPrefix(line, "[9]") {
			t.Errorf("line %d was made by the text of the mail: %q", i, line)
		}
	}
	if !strings.HasPrefix(lines[4], "From 发件人: ") || !strings.HasPrefix(lines[5], "Subject 主题: ") || !strings.HasPrefix(lines[6], "Text 正文: ") {
		t.Errorf("the lines are not the ones of the notice: %q", lines)
	}
}

func TestLongFieldsAreCutAndSendersAreWrittenWithWhatThereIs(t *testing.T) {
	long := strings.Repeat("长", 1000)
	_, body := Compose([]model.NoticeMail{{ReceivedAt: time.Now(), SenderName: long, SenderEmail: "a@example.com", Subject: long}}, time.Minute, 0)
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "Subject 主题: ") && len([]rune(line)) > len([]rune("Subject 主题: "))+301 {
			t.Errorf("a subject of 1,000 characters is cut at 300: %d", len([]rune(line)))
		}
		if strings.HasPrefix(line, "From 发件人: ") && len([]rune(line)) > len([]rune("From 发件人: "))+121+len(" <a@example.com>") {
			t.Errorf("a name of 1,000 characters is cut at 120: %d", len([]rune(line)))
		}
	}
	// an address is cut as well, at 200 characters
	_, body = Compose([]model.NoticeMail{{ReceivedAt: time.Now(), SenderEmail: strings.Repeat("a", 1000) + "@example.com"}}, time.Minute, 0)
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "From 发件人: ") && len([]rune(line)) > len([]rune("From 发件人: "))+201 {
			t.Errorf("an address of 1,000 characters is cut at 200: %d", len([]rune(line)))
		}
	}
	for want, m := range map[string]model.NoticeMail{
		"Jane Doe <jane@example.com>": {SenderName: "Jane Doe", SenderEmail: "jane@example.com"},
		"jane@example.com":            {SenderEmail: "jane@example.com"},
		"Jane Doe":                    {SenderName: "Jane Doe"},
		"(unknown)":                   {},
		"jane@example.com ":           {SenderName: "JANE@example.com", SenderEmail: "jane@example.com"}, // a name that is the address is not written twice
	} {
		want = strings.TrimSpace(want)
		if got := sender(m); got != want && !(strings.EqualFold(got, want)) {
			t.Errorf("%+v: %q, want %q", m, got, want)
		}
	}
}

func TestTheTimeIsTheTimeOfThisComputerAndTheWaitIsRoundedToMinutes(t *testing.T) {
	at := time.Date(2026, 12, 4, 23, 59, 0, 0, time.UTC)
	_, body := Compose([]model.NoticeMail{{ReceivedAt: at, SenderEmail: "a@example.com"}}, 90*time.Second, 0)
	if !strings.Contains(body, at.Local().Format("2006-01-02 15:04")) || !strings.Contains(body, "Unread for 2 minutes or more") {
		t.Errorf("%s", body)
	}
}

func TestTheTestMailHoldsNoMail(t *testing.T) {
	subject, body := SampleNotice("9.9.9")
	if !strings.Contains(subject, "test") || !strings.Contains(body, "9.9.9") || strings.Contains(body, "From 发件人") {
		t.Errorf("%q\n%s", subject, body)
	}
}
