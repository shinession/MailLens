// Package access decides what a signed-in person may see. There are exactly two kinds of people:
//
//   - the owner of the mailbox: the account whose e-mail address is the one the index belongs to (auth.owner_email). The
//     owner sees all mail and the state of the index;
//   - everybody else with an active account: they see only the mail they are part of, that is, mail whose sender, To,
//     Cc or Bcc holds their e-mail address, and nothing about the index as a whole.
//
// A person without an active account sees nothing. The decision is made again for every request from the account table
// (through a short cache), so a deactivation or a changed address counts within a minute; the session only says who
// the person is.
package access

import (
	"context"
	"errors"
	"strings"

	"maillens/internal/accounts"
	"maillens/internal/model"
)

// ErrNoAccount means the employee code has no active account (anymore).
var ErrNoAccount = errors.New("access: no active account")

type ctxKey struct{}

// WithPrincipal returns a context that carries who is asking, for the handlers below the guard.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns who is asking. A request that did not pass a guard has none: the caller must refuse it.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Principal is who is asking and what they may see.
type Principal struct {
	EE    string
	Name  string
	Email string // the address of the account, as stored
	Admin bool   // the owner of the mailbox
}

// Scope is the mail the principal may see.
func (p Principal) Scope() model.Scope {
	if p.Admin {
		return model.AllMail()
	}
	return model.MailOf(p.Email)
}

// HasAddress reports whether the account has an e-mail address that can be matched with mail, which a restricted person
// needs to see any (a placeholder such as "-" in the account table is none).
func (p Principal) HasAddress() bool { return model.ValidAddress(p.Email) }

// Users finds an account by employee code.
type Users interface {
	Lookup(ctx context.Context, ee string) (accounts.Account, bool, error)
}

// Resolver turns an employee code into a Principal.
type Resolver struct {
	Users      Users
	OwnerEmail string // auth.owner_email
}

// Resolve returns the principal of an employee code. It returns ErrNoAccount for a code without an active account, and
// any other error when the account table cannot be read (the caller must then refuse, not guess).
func (r *Resolver) Resolve(ctx context.Context, ee string) (Principal, error) {
	a, ok, err := r.Users.Lookup(ctx, ee)
	if err != nil {
		return Principal{}, err
	}
	if !ok || !a.Activated {
		return Principal{}, ErrNoAccount
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		name = strings.TrimSpace(a.EE)
	}
	return Principal{
		EE: strings.TrimSpace(a.EE), Name: name, Email: a.Email,
		Admin: accounts.SameEmail(a.Email, r.OwnerEmail),
	}, nil
}
