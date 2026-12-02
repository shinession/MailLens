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
	if got := scopeCond(model.AllMail(), "m", arg); got != "" || len(args) != 0 {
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
		if got := scopeCond(sc, "m", arg); got != "FALSE" || len(args) != 0 {
			t.Errorf("%s: %q %v (a scope without an address that can match lets nothing through, and sends nothing to the server)", name, got, args)
		}
	}
	got := scopeCond(model.Scope{Addrs: []string{" Una@Example.com ", "x\x00@example.com", "una@example.com"}}, "m", arg)
	if got != "m.people && $1::text[]" || !reflect.DeepEqual(args, []any{[]string{"una@example.com"}}) {
		t.Errorf("%q %#v", got, args)
	}
}
