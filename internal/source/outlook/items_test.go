package outlook

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"maillens/internal/model"
)

func TestTheKindsOfItemsAreToldApartByTheirClass(t *testing.T) {
	for _, c := range []struct {
		class                 string
		mail, meeting, report bool
	}{
		{"IPM.Note", true, false, false},
		{"", true, false, false},
		{" ipm.note.SMIME ", true, false, false},
		{"IPM.Notes", false, false, false},
		{"IPM.Schedule.Meeting.Request", false, true, false},
		{"ipm.schedule.meeting.resp.pos", false, true, false},
		{"IPM.Appointment", false, true, false},
		{"IPM.Appointment.Custom", false, true, false},
		{"IPM.AppointmentX", false, false, false},
		{"REPORT.IPM.Note.NDR", false, false, true},
		{"Report.IPM.Schedule.Meeting.Request.NDR", false, false, true},
		{"IPM.TaskRequest", false, false, false},
	} {
		if m, g, r := isMailClass(c.class), isMeetingClass(c.class), isReportClass(c.class); m != c.mail || g != c.meeting || r != c.report {
			t.Errorf("%q: mail %v, meeting %v, report %v", c.class, m, g, r)
		}
	}
}

func TestTheTextOfAMeetingBeginsWithWhenAndWhere(t *testing.T) {
	sg := time.FixedZone("SGT", 8*3600)
	at := func(s string) time.Time { // a time in Singapore, as Outlook gives it: in UTC
		x, err := time.ParseInLocation("2006-01-02 15:04", s, sg)
		if err != nil {
			t.Fatal(err)
		}
		return x.UTC()
	}
	for name, c := range map[string]struct {
		m    meeting
		want string
	}{
		"one day": {meeting{Start: at("2026-12-21 14:00"), End: at("2026-12-21 17:30"), Where: " Room 5\r\n (2F) "},
			"When 时间: 2026-12-21 14:00 - 17:30\r\nWhere 地点: Room 5 (2F)\r\n\r\n"},
		"the day is the one of the reader": {meeting{Start: at("2026-12-21 07:00"), End: at("2026-12-21 08:30")}, // 2026-12-20 23:00 in UTC
			"When 时间: 2026-12-21 07:00 - 08:30\r\n\r\n"},
		"over midnight": {meeting{Start: at("2026-12-21 22:00"), End: at("2026-12-22 06:00")},
			"When 时间: 2026-12-21 22:00 - 2026-12-22 06:00\r\n\r\n"},
		"all day": {meeting{Start: at("2026-12-25 00:00"), End: at("2026-12-26 00:00"), AllDay: true},
			"When 时间: 2026-12-25 (all day 全天)\r\n\r\n"},
		"several days": {meeting{Start: at("2026-12-25 00:00"), End: at("2026-12-28 00:00"), AllDay: true},
			"When 时间: 2026-12-25 - 2026-12-27 (all day 全天)\r\n\r\n"},
		"all day in another time zone": {meeting{Start: at("2026-12-25 08:00"), End: at("2026-12-26 08:00"), AllDay: true},
			"When 时间: 2026-12-25 08:00 - 2026-12-26 08:00\r\n\r\n"},
		"a series": {meeting{Start: at("2026-12-21 09:00"), End: at("2026-12-21 09:15"), Repeats: "every Monday"},
			"When 时间: 2026-12-21 09:00 - 09:15\r\nRepeats 重复: every Monday\r\n\r\n"},
		"no end":                  {meeting{Start: at("2026-12-21 09:00")}, "When 时间: 2026-12-21 09:00\r\n\r\n"},
		"an end before the start": {meeting{Start: at("2026-12-21 09:00"), End: at("2026-12-20 09:00")}, "When 时间: 2026-12-21 09:00\r\n\r\n"},
		"only a place":            {meeting{Where: "Room 5"}, "Where 地点: Room 5\r\n\r\n"},
		"nothing":                 {meeting{Where: " \r\n"}, ""},
	} {
		if got := c.m.header(sg); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// garbled is the text of a report as Outlook gives it when it takes 8 bit text for UTF-16.
func garbled(b []byte) string {
	if len(b)%2 == 1 {
		b = append(b, 0)
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return string(utf16.Decode(u))
}

func TestTheTextOfAReportIsRepairedOnlyWhenItIsBroken(t *testing.T) {
	const text = "Your message did not reach some or all of the intended recipients.\r\n\r\n550 5.1.1 User unknown"
	for name, c := range map[string]struct{ in, want string }{
		"letters in pairs":      {garbled([]byte(text)), text},
		"an odd number":         {garbled([]byte(text + "!")), text + "!"},
		"UTF-8 under the ASCII": {garbled([]byte(text + " 未送达")), text + " 未送达"},
		"another code page":     {garbled(append([]byte(text), 0xE9)), text + "é"},
		"a right text":          {text, text},
		"a right Chinese text":  {"您的邮件未能送达以下收件人：张三。原因：用户不存在，请检查地址后重试。", "您的邮件未能送达以下收件人：张三。原因：用户不存在，请检查地址后重试。"},
		"both languages":        {"Delivery has failed 传递失败 to these recipients", "Delivery has failed 传递失败 to these recipients"},
		"an emoji":              {"😀 read", "😀 read"},
		"short":                 {"ok", "ok"},
		"one letter":            {"a", "a"},
		"nothing":               {"", ""},
	} {
		if got := reportText(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if g := garbled([]byte(text)); g == text || strings.Contains(g, "message") {
		t.Fatal("the test text is not broken")
	}
}

func TestTheRoomOfAMeetingIsNoBccRecipient(t *testing.T) {
	for _, c := range []struct {
		kind      int64
		ofMeeting bool
		want      int
		ok        bool
	}{
		{1, true, model.RcptTo, true}, {2, true, model.RcptCc, true}, {3, true, model.RcptCc, true}, {0, true, model.RcptTo, true}, {4, true, 0, false},
		{1, false, model.RcptTo, true}, {2, false, model.RcptCc, true}, {3, false, model.RcptBcc, true}, {0, false, 0, false},
	} {
		r, ok := RecipientFromValues(c.kind, "Room 5", "room5@example.com", c.ofMeeting)
		if ok != c.ok || r.Kind != c.want {
			t.Errorf("type %d, meeting %v: %+v %v", c.kind, c.ofMeeting, r, ok)
		}
	}
}
