package model

import (
	"reflect"
	"testing"
)

func TestNormalizeAddress(t *testing.T) {
	for in, want := range map[string]string{" Jane.Doe@Example.COM ": "jane.doe@example.com", "": "", "  ": ""} {
		if got := NormalizeAddress(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestAddressesSortRecipientsByRoleAndListEverybodyOnce(t *testing.T) {
	a := AddressesOf("Sender@Example.com", []Recipient{
		{Kind: RcptTo, Name: "Una", Address: "una@example.com"},
		{Kind: RcptTo, Name: "Una again", Address: " UNA@example.com "},
		{Kind: RcptCc, Name: "Cora", Address: "cora@example.com"},
		{Kind: RcptBcc, Name: "Ben", Address: "ben@example.com"},
		{Kind: RcptCc, Name: "Sender in Cc", Address: "sender@example.com"},
	})
	if want := []string{"una@example.com"}; !reflect.DeepEqual(a.To, want) {
		t.Errorf("to %v", a.To)
	}
	if want := []string{"cora@example.com", "sender@example.com"}; !reflect.DeepEqual(a.Cc, want) {
		t.Errorf("cc %v", a.Cc)
	}
	if want := []string{"ben@example.com"}; !reflect.DeepEqual(a.Bcc, want) {
		t.Errorf("bcc %v", a.Bcc)
	}
	want := []string{"sender@example.com", "una@example.com", "cora@example.com", "ben@example.com"}
	if !reflect.DeepEqual(a.People, want) {
		t.Errorf("people %v, want %v", a.People, want)
	}
}

func TestAddressesLeaveOutWhatIsNoAddress(t *testing.T) {
	a := AddressesOf("", []Recipient{
		{Kind: RcptTo, Name: "Unresolved", Address: ""},
		{Kind: RcptTo, Name: "Exchange DN", Address: "/O=EXCH/OU=X/CN=RECIPIENTS/CN=abc"},
		{Kind: 9, Name: "Unknown kind", Address: "who@example.com"},
		{Kind: RcptTo, Name: "Fine", Address: "fine@example.com"},
	})
	if want := []string{"fine@example.com"}; !reflect.DeepEqual(a.People, want) || !reflect.DeepEqual(a.To, want) {
		t.Errorf("%+v", a)
	}
	if empty := AddressesOf("", nil); len(empty.People) != 0 || empty.To != nil {
		t.Errorf("%+v", empty)
	}
}

func TestScopes(t *testing.T) {
	if !AllMail().All || AllMail().Nothing() {
		t.Error("all mail")
	}
	s := MailOf(" Una@Example.com ", "", "una@example.com", "ben@example.com")
	if s.All || !reflect.DeepEqual(s.Addrs, []string{"una@example.com", "ben@example.com"}) || s.Nothing() {
		t.Errorf("%+v", s)
	}
	if !MailOf().Nothing() || !MailOf("", "  ").Nothing() || !(Scope{}).Nothing() {
		t.Error("no address, no mail: the zero scope is the safe one")
	}
}

func TestWhatIsAnAddress(t *testing.T) {
	for _, ok := range []string{
		"una@example.com", " Una@Example.COM ", "o'brien@example.com", "a@b", "a.b+tag@sub.example.com", "用户@example.com",
	} {
		if !ValidAddress(ok) {
			t.Errorf("%q is an address", ok)
		}
	}
	for _, bad := range []string{
		"", "  ", "-", "n/a", "N/A", "@", "a@", "@b", "a@@b", "a@b@c", "a b@example.com", "a@exa mple.com", "a\tb@example.com",
		"a b@example.com", "a,b@example.com", "a@example.com,b@example.com", "a@example.com;b@example.com",
		"<a@example.com>", `"a"@example.com`, `a\@b`, "a\x00@example.com", "a\x07@example.com", "a\xff@example.com",
		"/O=EXCH/OU=X/CN=RECIPIENTS/CN=abc", "Una Person",
	} {
		if ValidAddress(bad) {
			t.Errorf("%q is not an address", bad)
		}
	}
}

// A text that is no address is never put into a scope, whatever the account table holds: a person whose account has "-"
// instead of an address sees nothing, and nothing that is not an address can be matched against what messages hold.
func TestScopesLeaveOutWhatIsNoAddress(t *testing.T) {
	s := MailOf("-", "n/a", "una@example.com", "a@example.com,b@example.com", "x\x00@example.com", "bad\xff@example.com")
	if want := []string{"una@example.com"}; !reflect.DeepEqual(s.Addrs, want) {
		t.Errorf("%v, want %v", s.Addrs, want)
	}
	if !MailOf("-", "N/A", "@").Nothing() {
		t.Error("only placeholders: nothing")
	}
	// a scope made by hand is judged by what it holds, not by how many entries it has
	if !(Scope{Addrs: []string{"  ", "-"}}).Nothing() {
		t.Error("blank entries let nothing through")
	}
	if got := (Scope{Addrs: []string{" Una@Example.com ", "una@example.com", "x\x00@example.com", ""}}).Matchable(); !reflect.DeepEqual(got, []string{"una@example.com"}) {
		t.Errorf("matchable %v", got)
	}
	if got := AllMail().Matchable(); len(got) != 0 {
		t.Errorf("the owner has no address list: %v", got)
	}
}

func TestAddressesLeaveOutAJunkThatHoldsAnAt(t *testing.T) {
	a := AddressesOf("a@@b", []Recipient{
		{Kind: RcptTo, Address: "x@y@z"},
		{Kind: RcptTo, Address: "one@example.com;two@example.com"},
		{Kind: RcptCc, Address: "-"},
		{Kind: RcptBcc, Address: "ok@example.com"},
	})
	if want := []string{"ok@example.com"}; !reflect.DeepEqual(a.People, want) || len(a.To) != 0 || len(a.Cc) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestTheKeysOfShares(t *testing.T) {
	for in, want := range map[string]string{" Ben@Example.com ": "ben@example.com", "*": "*", " * ": "*", "": "", "**": "", "ben": "", "a@b.c,d@e.f": "", "x\x00@example.com": ""} {
		got, ok := ShareKey(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	if got := ShareKeysOf(" Ben@Example.com"); !reflect.DeepEqual(got, []string{"ben@example.com", "*"}) {
		t.Errorf("%v", got)
	}
	for _, none := range []string{"", "-", "*"} { // nobody can make their account the key of everybody
		if got := ShareKeysOf(none); !reflect.DeepEqual(got, []string{"*"}) {
			t.Errorf("%q: %v", none, got)
		}
	}
	sc := Scope{Shared: []string{"Ben@example.com", "*", "ben@example.com", "nope", ""}}
	if got := sc.SharedKeys(); !reflect.DeepEqual(got, []string{"ben@example.com", "*"}) {
		t.Errorf("%v", got)
	}
	if sc.Nothing() || (Scope{Shared: []string{"nope"}}).Nothing() != true {
		t.Error("a scope with a key that can match lets mail through, one without does not")
	}
	reg := Scope{Mailboxes: map[int]Scope{1: {}, 2: {Shared: []string{"*"}}}}
	if reg.Nothing() || reg.Owns(2) {
		t.Errorf("a register with a share: nothing %v, owns %v", reg.Nothing(), reg.Owns(2))
	}
}
