package pg

import (
	"context"
	"testing"

	"maillens/internal/model"
)

// These tests need the scratch PostgreSQL of pg_integration_test.go (MAILLENS_TEST_PG).

// aMailOf is a mail from sender to the To, Cc and Bcc lists, read completely.
func aMailOf(entry, sender string, to, cc, bcc []string) model.Message {
	m := mailFrom(boxStore, entry, "Somebody", sender)
	m.Recipients = nil
	for _, a := range to {
		m.Recipients = append(m.Recipients, model.Recipient{Kind: model.RcptTo, Name: "To " + a, Address: a})
	}
	for _, a := range cc {
		m.Recipients = append(m.Recipients, model.Recipient{Kind: model.RcptCc, Name: "Cc " + a, Address: a})
	}
	for _, a := range bcc {
		m.Recipients = append(m.Recipients, model.Recipient{Kind: model.RcptBcc, Name: "Bcc " + a, Address: a})
	}
	m.BccNames = "somebody"
	return m
}

// rolesOf runs a search and returns what the person is in each hit, by the entry id of the hit.
func rolesOf(t *testing.T, d *DB, p model.SearchParams) map[string]string {
	t.Helper()
	p.Limit = 100
	res, err := d.Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	k, err := d.Known(context.Background(), boxStore)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]string{}
	for entry, kn := range k {
		byID[kn.ID] = entry
	}
	out := map[string]string{}
	for _, h := range res.Hits {
		out[byID[h.ID]] = h.Role
	}
	return out
}

func seedRoles(t *testing.T, d *DB) {
	t.Helper()
	const other = "other@example.com"
	put(t, d,
		aMailOf("SENT", jane, []string{other}, nil, nil),                                 // the person sent it
		aMailOf("SELF", jane, []string{jane}, []string{jane}, []string{jane}),            // sent to themselves: still one that they sent
		aMailOf("TO", other, []string{jane, "x@example.com"}, nil, nil),                  // in To
		aMailOf("CC", other, []string{"x@example.com"}, []string{jane}, nil),             // in Cc
		aMailOf("TOCC", other, []string{jane}, []string{jane}, nil),                      // in To and in Cc: To
		aMailOf("BCC", other, []string{"x@example.com"}, nil, []string{jane}),            // in Bcc
		aMailOf("CCBCC", other, nil, []string{jane}, []string{jane}),                     // in Cc and in Bcc: Cc
		aMailOf("NOT", other, []string{"x@example.com"}, []string{"y@example.com"}, nil), // not part of it
		aMailOf("MIXED", other, []string{"JANE.Doe@Example.COM"}, nil, nil),              // an address in another case
	)
}

func TestTheRoleSaysWhatThePersonIsInEachMail(t *testing.T) {
	d := openIT(t)
	seedRoles(t, d)
	want := map[string]string{
		"SENT": model.RoleSender, "SELF": model.RoleSender, "TO": model.RoleTo, "CC": model.RoleCc, "TOCC": model.RoleTo,
		"BCC": model.RoleBcc, "CCBCC": model.RoleCc, "NOT": "", "MIXED": model.RoleTo,
	}
	// the owner sees all mail, and is told what they are in each
	got := rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: []string{jane}})
	for entry, w := range want {
		if got[entry] != w {
			t.Errorf("%s: role %q, want %q", entry, got[entry], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("hits: %v", got)
	}

	// somebody else sees the mail that they are part of, and is told the same about it
	got = rolesOf(t, d, model.SearchParams{Scope: model.MailOf(jane), Me: []string{jane}})
	if len(got) != 8 || got["NOT"] != "" || got["TO"] != model.RoleTo || got["BCC"] != model.RoleBcc || got["SENT"] != model.RoleSender {
		t.Errorf("a person who is in 8 of the 9 mails: %v", got)
	}
}

func TestTheRoleIsOnlyAskedForWhenThePersonHasAnAddress(t *testing.T) {
	d := openIT(t)
	seedRoles(t, d)
	for name, me := range map[string][]string{"nobody": nil, "a placeholder": {"-", "n/a"}, "a text with a space": {"jane doe@example.com"}} {
		for entry, role := range rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: me}) {
			if role != "" {
				t.Errorf("%s: %s has the role %q", name, entry, role)
			}
		}
	}
}

func TestTheRoleIsTheSameInEveryShapeOfTheSearch(t *testing.T) {
	d := openIT(t)
	seedRoles(t, d)
	for name, p := range map[string]model.SearchParams{
		"no words":             {},
		"words by relevance":   {Query: "somebody"},
		"words by date":        {Query: "somebody", Sort: "date"},
		"a filter and no word": {From: "example.com"},
	} {
		p.Scope, p.Me = model.AllMail(), []string{jane}
		got := rolesOf(t, d, p)
		if got["SENT"] != model.RoleSender || got["TO"] != model.RoleTo || got["CC"] != model.RoleCc || got["BCC"] != model.RoleBcc || got["NOT"] != "" {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestTheRoleFallsBackToTheListsThatAreThereWhenTheJSONIsNot(t *testing.T) {
	d := openIT(t)
	seedRoles(t, d)
	// a message whose recipients were read by the recipients pass only: who it is about and its Bcc list are there, the lists to
	// show are not (the content pass has not run)
	if _, err := d.pool.Exec(context.Background(), d.q(`UPDATE {s}.message SET recipients = '[]'::jsonb`)); err != nil {
		t.Fatal(err)
	}
	got := rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: []string{jane}})
	for entry, w := range map[string]string{
		"SENT": model.RoleSender, "SELF": model.RoleSender,
		"TO": model.RoleNamed, "CC": model.RoleNamed, "TOCC": model.RoleNamed, // about the person, how is not known
		"BCC": model.RoleBcc, "CCBCC": model.RoleBcc, // the Bcc list is kept apart
		"NOT": "", "MIXED": model.RoleNamed,
	} {
		if got[entry] != w {
			t.Errorf("%s: role %q, want %q", entry, got[entry], w)
		}
	}
}

func TestTheRoleOfAMailWhoseRecipientsWereNotReadIsTheSenderOrNothing(t *testing.T) {
	d := openIT(t)
	sent := mailFrom(boxStore, "SENT", "Jane Doe", jane)
	sent.RecipientsRead = false
	received := mailFrom(boxStore, "GOT", "Bob Roe", "bob@example.com")
	received.RecipientsRead = false
	put(t, d, sent, received)
	got := rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: []string{jane}})
	if got["SENT"] != model.RoleSender || got["GOT"] != "" {
		t.Errorf("%v", got)
	}
}

func TestTheRoleKnowsTheSenderWhateverTheCaseOfTheAddress(t *testing.T) {
	d := openIT(t)
	put(t, d, aMailOf("UPPER", "Jane.DOE@Example.COM", []string{"other@example.com"}, nil, nil))
	got := rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: []string{jane}})
	if got["UPPER"] != model.RoleSender {
		t.Errorf("%v", got)
	}
}

func TestTheRoleReadsTheBccListFromTheJSONWhenItsColumnIsEmpty(t *testing.T) {
	d := openIT(t)
	seedRoles(t, d)
	if _, err := d.pool.Exec(context.Background(), d.q(`UPDATE {s}.message SET bcc_addrs = '{}'`)); err != nil {
		t.Fatal(err)
	}
	got := rolesOf(t, d, model.SearchParams{Scope: model.AllMail(), Me: []string{jane}})
	if got["BCC"] != model.RoleBcc || got["CCBCC"] != model.RoleCc || got["TO"] != model.RoleTo {
		t.Errorf("%v", got)
	}
}
