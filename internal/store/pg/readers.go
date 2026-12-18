package pg

import (
	"context"
	"errors"
	"slices"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The owner of a mailbox of the register can share the whole of it with named people: they see all of its mail, the mail
// that comes later as well (model.Scope.Whole), but nothing that only the owner sees, and they cannot share it on. The
// people are rows of the table mailbox_reader of the register (register migration 2), so the resolver, which reads the
// register for every request anyway, knows them without a look into every index. Nothing here logs an address.

// readerKeys are the addresses in their stored form, each once; ok is false when one of them is no address (the key of
// everybody is none: a whole mailbox is only shared with named people).
func readerKeys(keys []string) (out []string, ok bool) {
	for _, k := range keys {
		k, valid := model.ShareKey(k)
		if !valid || k == model.ShareEveryone {
			return nil, false
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, true
}

// ownedBox checks that the person owns the mailbox with the number and that the page shows it (else store.ErrOwnerOnly).
func (m *Multi) ownedBox(ctx context.Context, scope model.Scope, number int) error {
	if !scope.Owns(number) {
		return store.ErrOwnerOnly
	}
	if _, err := m.Mailboxes(ctx); err != nil {
		return err
	}
	if _, _, ok := m.box(number); !ok {
		return store.ErrOwnerOnly
	}
	return nil
}

// ShareMailbox shares the whole mailbox with the number, which the person must own (else store.ErrOwnerOnly), with the
// people whose addresses are the keys; by is the employee code of the person. It returns how many of them are new.
// ErrTooManyReaders: the mailbox would be shared with more than model.MaxMailboxReaders people, and nothing changed.
func (m *Multi) ShareMailbox(ctx context.Context, scope model.Scope, number int, keys []string, by string) (int64, error) {
	keys, ok := readerKeys(keys)
	if !ok || len(keys) == 0 {
		return 0, errors.New("a whole mailbox is shared with people: their addresses are needed")
	}
	if err := m.ownedBox(ctx, scope, number); err != nil {
		return 0, err
	}
	added, err := m.home.AddMailboxReaders(ctx, number, keys, by)
	m.Refresh()
	if errors.Is(err, store.ErrNotFound) {
		return 0, store.ErrOwnerOnly // the mailbox went from the register meanwhile
	}
	return added, err
}

// UnshareMailbox takes the whole mailbox with the number, which the person must own, back from the people whose addresses
// are the keys, or from everybody it is shared with when keys is empty. It returns how many people lost it.
func (m *Multi) UnshareMailbox(ctx context.Context, scope model.Scope, number int, keys []string) (int64, error) {
	keys, ok := readerKeys(keys)
	if !ok {
		return 0, errors.New("a key of a whole mailbox is not an address")
	}
	if err := m.ownedBox(ctx, scope, number); err != nil {
		return 0, err
	}
	removed, err := m.home.RemoveMailboxReaders(ctx, number, keys)
	m.Refresh()
	return removed, err
}
