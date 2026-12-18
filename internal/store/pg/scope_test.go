package pg

import (
	"fmt"
	"reflect"
	"testing"

	"maillens/internal/model"
)

func TestTheConditionOfAScopeIsMadeOfAddressesThatCanMatch(t *testing.T) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if got := scopeCond(model.AllMail(), "s", "m", arg); got != "" || len(args) != 0 {
		t.Errorf("the owner has no condition: %q %v", got, args)
	}
	for name, sc := range map[string]model.Scope{
		"nobody":              {},
		"blank entries":       {Addrs: []string{"", "  "}},
		"a NUL byte":          {Addrs: []string{"x\x00@example.com"}},
		"invalid UTF-8":       {Addrs: []string{"bad\xff@example.com"}},
		"a placeholder":       {Addrs: []string{"-", "n/a"}},
		"a list in one entry": {Addrs: []string{"a@example.com,b@example.com"}},
	} {
		if got := scopeCond(sc, "s", "m", arg); got != "FALSE" || len(args) != 0 {
			t.Errorf("%s: %q %v (a scope without an address that can match lets nothing through, and sends nothing to the server)", name, got, args)
		}
	}
	got := scopeCond(model.Scope{Addrs: []string{" Una@Example.com ", "x\x00@example.com", "una@example.com"}}, "s", "m", arg)
	if got != "m.people && $1::text[]" || !reflect.DeepEqual(args, []any{[]string{"una@example.com"}}) {
		t.Errorf("%q %#v", got, args)
	}
}

func TestTheConditionOfAScopeWithSharesReadsTheSharesOfItsSchema(t *testing.T) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	for name, sc := range map[string]model.Scope{
		"keys that are not keys": {Shared: []string{"", "**", "x\x00@example.com", "a@example.com,b@example.com"}},
		"no keys":                {Shared: []string{}},
	} {
		if got := scopeCond(sc, "ml_a", "m", arg); got != "FALSE" || len(args) != 0 {
			t.Errorf("%s: %q %v", name, got, args)
		}
	}
	got := scopeCond(model.Scope{Shared: []string{" Ben@Example.com", "*", "ben@example.com"}}, "ml_a", "m", arg)
	want := `m.id = ANY (ARRAY (SELECT sh.message_id FROM "ml_a".share sh WHERE sh.grantee = ANY ($1::text[])))`
	if got != want || !reflect.DeepEqual(args, []any{[]string{"ben@example.com", "*"}}) {
		t.Errorf("%q %#v", got, args)
	}
	args = nil
	got = scopeCond(model.Scope{Addrs: []string{"ben@example.com"}, Shared: []string{"ben@example.com", "*"}}, "ml_a", "o", arg)
	want = `(o.people && $1::text[] OR o.id = ANY (ARRAY (SELECT sh.message_id FROM "ml_a".share sh WHERE sh.grantee = ANY ($2::text[]))))`
	if got != want || len(args) != 2 {
		t.Errorf("%q %#v", got, args)
	}
	if got := scopeCond(model.Scope{All: true, Shared: []string{"*"}}, "ml_a", "m", arg); got != "" {
		t.Errorf("all mail with keys: %q", got)
	}
}
