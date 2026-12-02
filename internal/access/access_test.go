package access

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"maillens/internal/accounts"
	"maillens/internal/model"
)

type fakeUsers struct {
	accts map[string]accounts.Account
	err   error
}

func (f fakeUsers) Lookup(_ context.Context, ee string) (accounts.Account, bool, error) {
	if f.err != nil {
		return accounts.Account{}, false, f.err
	}
	a, ok := f.accts[ee]
	return a, ok, nil
}

func resolver() *Resolver {
	return &Resolver{
		OwnerEmail: "owner@example.com",
		Users: fakeUsers{accts: map[string]accounts.Account{
			"OW01": {EE: "OW01", Name: "Olive Owner", Email: " Owner@Example.COM ", Activated: true},
			"OW02": {EE: "OW02", Name: "Olive Owner (inactive copy)", Email: "owner@example.com", Activated: false},
			"US01": {EE: "US01", Name: "Una User", Email: "una@example.com", Activated: true},
			"US02": {EE: "US02", Name: "", Email: "noname@example.com", Activated: true},
			"US03": {EE: "US03", Name: "Nora NoAddress", Email: "  ", Activated: true},
			"US04": {EE: "US04", Name: "Placeholder Pat", Email: "-", Activated: true},
			"AD01": {EE: "AD01", Name: "Dash Admin", Email: "admin@example.com", Activated: true},
		}},
	}
}

func TestTheOwnerOfTheMailboxIsTheAdministratorWhateverTheSpellingOfTheAddress(t *testing.T) {
	p, err := resolver().Resolve(context.Background(), "OW01")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Admin || p.EE != "OW01" || p.Name != "Olive Owner" {
		t.Errorf("%+v", p)
	}
	if s := p.Scope(); !s.All {
		t.Errorf("the owner sees all mail: %+v", s)
	}
}

func TestEverybodyElseSeesOnlyTheMailTheyArePartOf(t *testing.T) {
	p, err := resolver().Resolve(context.Background(), "US01")
	if err != nil {
		t.Fatal(err)
	}
	if p.Admin {
		t.Error("not the owner")
	}
	want := model.Scope{Addrs: []string{"una@example.com"}}
	if got := p.Scope(); got.All || !reflect.DeepEqual(got, want) {
		t.Errorf("scope %+v, want %+v", got, want)
	}
	// a Dash administrator is not the administrator of this mailbox: only the address counts
	p, err = resolver().Resolve(context.Background(), "AD01")
	if err != nil || p.Admin {
		t.Errorf("%+v %v", p, err)
	}
}

func TestSomebodyWithoutAnAddressSeesNothing(t *testing.T) {
	p, err := resolver().Resolve(context.Background(), "US03")
	if err != nil {
		t.Fatal(err)
	}
	if p.HasAddress() || !p.Scope().Nothing() || p.Admin {
		t.Errorf("%+v scope %+v", p, p.Scope())
	}
}

// A placeholder in the table of accounts is no address: it says so on the page, and it matches nothing.
func TestAPlaceholderIsNoAddress(t *testing.T) {
	p, err := resolver().Resolve(context.Background(), "US04")
	if err != nil {
		t.Fatal(err)
	}
	if p.HasAddress() || !p.Scope().Nothing() || p.Admin {
		t.Errorf("%+v scope %+v", p, p.Scope())
	}
}

func TestNobodyWithoutAnActiveAccountGetsIn(t *testing.T) {
	for _, ee := range []string{"OW02", "NOBODY", ""} {
		if _, err := resolver().Resolve(context.Background(), ee); !errors.Is(err, ErrNoAccount) {
			t.Errorf("%q: %v", ee, err)
		}
	}
	// the inactive record carries the owner's address, and still gives nothing: activation comes first
}

func TestAFailureToReadTheTableIsNotAnAnswer(t *testing.T) {
	boom := errors.New("connection refused")
	r := &Resolver{OwnerEmail: "owner@example.com", Users: fakeUsers{err: boom}}
	p, err := r.Resolve(context.Background(), "OW01")
	if !errors.Is(err, boom) || errors.Is(err, ErrNoAccount) {
		t.Errorf("the error is passed on as it is: %v", err)
	}
	if p.Admin || !p.Scope().Nothing() {
		t.Errorf("no principal with rights comes out of a failure: %+v", p)
	}
}

func TestTheNameFallsBackToTheEmployeeCode(t *testing.T) {
	p, err := resolver().Resolve(context.Background(), "US02")
	if err != nil || p.Name != "US02" {
		t.Errorf("%+v %v", p, err)
	}
}

func TestAnEmptyOwnerAddressMakesNobodyAdministrator(t *testing.T) {
	r := resolver()
	r.OwnerEmail = ""
	p, err := r.Resolve(context.Background(), "US03") // the account with a blank address
	if err != nil || p.Admin {
		t.Errorf("blank equals blank must not make an administrator: %+v %v", p, err)
	}
}
