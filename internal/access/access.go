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
//
// On a page that shows the mailboxes of the register of its database (Resolver.Mailboxes is set), the same is decided for
// every mailbox: its owner (the account whose address is the owner_email of the mailbox) sees all of it; everybody else
// sees the mail they are part of when the mailbox is shared, and none of it when it is private, and in either mode the
// single messages that the owner shared with them or with everybody who signs in, and all of it when the owner shared the
// whole mailbox with them (but still not what only the owner sees). A person is the administrator of the page when they
// own at least one of the mailboxes.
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
	Admin bool   // the owner of the mailbox; on a page of a register, the owner of at least one of its mailboxes
	// Mailboxes is set on a page of a register: the scope of the person in each mailbox, by number (see model.Scope).
	Mailboxes map[int]model.Scope
}

// Scope is the mail the principal may see.
func (p Principal) Scope() model.Scope {
	if p.Mailboxes != nil {
		return model.Scope{Mailboxes: p.Mailboxes}
	}
	if p.Admin {
		return model.AllMail()
	}
	return model.MailOf(p.Email)
}

// Owns says whether the person owns the mailbox with the number (0: the one mailbox of a page without a register).
func (p Principal) Owns(number int) bool { return p.Scope().Owns(number) }

// Mailboxes lists the mailboxes of the register of the database, for a page that shows them all.
type Mailboxes interface {
	Mailboxes(ctx context.Context) ([]model.Mailbox, error)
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
	OwnerEmail string // auth.owner_email: the owner on a page without a register
	// Mailboxes, when set, makes the page one of the register: the owner of each mailbox is its own owner_email, and its
	// mode says what the others see. A register that cannot be read refuses the request, like an account table that cannot.
	Mailboxes Mailboxes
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
	p := Principal{EE: strings.TrimSpace(a.EE), Name: name, Email: a.Email}
	if r.Mailboxes == nil {
		p.Admin = accounts.SameEmail(a.Email, r.OwnerEmail)
		return p, nil
	}
	boxes, err := r.Mailboxes.Mailboxes(ctx)
	if err != nil {
		return Principal{}, err
	}
	p.Mailboxes = make(map[int]model.Scope, len(boxes))
	for _, b := range boxes {
		var sc model.Scope
		switch {
		case model.ValidAddress(b.OwnerEmail) && accounts.SameEmail(a.Email, b.OwnerEmail):
			p.Mailboxes[b.Number] = model.AllMail()
			p.Admin = true
			continue
		case b.Mode == model.MailboxShared:
			sc = model.MailOf(a.Email)
		default: // private, or a mode this version does not know: nothing but what is shared
		}
		if b.Shares { // the messages the owner shared with the person, or with everybody
			sc.Shared = model.ShareKeysOf(a.Email)
		}
		// the whole mailbox, when its owner shared it with the person: all of its mail, but not what only the owner sees
		sc.Whole = b.HasReader(a.Email)
		p.Mailboxes[b.Number] = sc
	}
	return p, nil
}
