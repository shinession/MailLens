package pg

import (
	"strings"

	"maillens/internal/model"
)

// scopeCond is the condition that lets the mail of a scope through, for the message table under the given alias. It is
// empty when the scope is all mail, FALSE when it lets nothing through, and otherwise matches the messages that are about
// one of the addresses. The addresses go in as one argument (arg adds it and returns its placeholder).
//
// Every statement that returns mail, or counts it, goes through here: a person is never shown a message that the
// condition does not let through.
func scopeCond(s model.Scope, alias string, arg func(any) string) string {
	if s.All {
		return ""
	}
	// Only texts that can be an address go in (no NUL, no invalid UTF-8, which would fail the statement instead of
	// matching nothing), and a scope with none of them lets nothing through.
	addrs := s.Matchable()
	if len(addrs) == 0 {
		return "FALSE"
	}
	return alias + ".people && " + arg(addrs) + "::text[]"
}

// whereOf turns a list of conditions into a WHERE clause, or nothing.
func whereOf(conds ...string) string {
	var kept []string
	for _, c := range conds {
		if c != "" {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(kept, " AND ")
}
