package pg

import (
	"strings"

	"maillens/internal/model"
)

// scopeCond is the condition that lets the mail of a scope through, for the message table under the given alias. It is
// empty when the scope is all mail (the owner's, or a person's the owner shared the whole mailbox with), FALSE when it lets
// nothing through, and otherwise matches the messages that are about
// one of the addresses, or that the owner shared under one of the keys of the scope (in the table share of the schema,
// which only a scope with keys reads). The addresses and the keys go in as one argument each (arg adds it and returns its
// placeholder).
//
// Every statement that returns mail, or counts it, goes through here: a person is never shown a message that the
// condition does not let through.
func scopeCond(s model.Scope, schema, alias string, arg func(any) string) string {
	if s.SeesAll() {
		return ""
	}
	// Only texts that can be an address (or the key of everybody) go in (no NUL, no invalid UTF-8, which would fail the
	// statement instead of matching nothing), and a scope with none of them lets nothing through.
	var conds []string
	if addrs := s.Matchable(); len(addrs) > 0 {
		conds = append(conds, alias+".people && "+arg(addrs)+"::text[]")
	}
	if keys := s.SharedKeys(); len(keys) > 0 {
		// The shared ids are read once per statement (an ARRAY of a subquery that does not depend on the row is an init
		// plan), so the condition is an index lookup by id, which an OR with the people can join in a bitmap.
		conds = append(conds, alias+`.id = ANY (ARRAY (SELECT sh.message_id FROM "`+schema+`".share sh WHERE sh.grantee = ANY (`+arg(keys)+`::text[])))`)
	}
	switch len(conds) {
	case 0:
		return "FALSE"
	case 1:
		return conds[0]
	}
	return "(" + strings.Join(conds, " OR ") + ")"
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
