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

type fakeBoxes struct {
	boxes []model.Mailbox
	err   error
}

func (f fakeBoxes) Mailboxes(context.Context) ([]model.Mailbox, error) { return f.boxes, f.err }

// register is a page of three mailboxes: 1 is Olive's and private, 2 is Una's and shared, 3 belongs to a placeholder and
// is shared, 4 has a mode this version does not know.
func register() *Resolver {
	r := resolver()
	r.Mailboxes = fakeBoxes{boxes: []model.Mailbox{
		{Number: 1, Schema: "ml_ow01", OwnerEmail: "owner@example.com", Mode: model.MailboxPrivate},
		{Number: 2, Schema: "ml_us01", OwnerEmail: " UNA@example.com", Mode: model.MailboxShared},
		{Number: 3, Schema: "ml_placeholder", OwnerEmail: "-", Mode: model.MailboxShared},
		{Number: 4, Schema: "ml_future", OwnerEmail: "admin@example.com", Mode: "public"},
	}}
	return r
}

func TestOnAPageOfTheRegisterEachMailboxHasItsOwnOwnerAndMode(t *testing.T) {
	ctx := context.Background()
	una := model.MailOf("una@example.com")
	for _, c := range []struct {
		ee    string
		admin bool
		want  map[int]model.Scope
	}{
		// Olive owns 1; 2 and 3 are shared; 4 is a mode that is not known, so nothing of it (she does not own it)
		{"OW01", true, map[int]model.Scope{1: model.AllMail(), 2: model.MailOf("owner@example.com"), 3: model.MailOf("owner@example.com"), 4: {}}},
		// Una owns 2; nothing of Olive's private 1
		{"US01", true, map[int]model.Scope{1: {}, 2: model.AllMail(), 3: una, 4: {}}},
		// somebody who owns nothing is no administrator; the owner of 4 owns it whatever its mode
		{"US02", false, map[int]model.Scope{1: {}, 2: model.MailOf("noname@example.com"), 3: model.MailOf("noname@example.com"), 4: {}}},
		{"AD01", true, map[int]model.Scope{1: {}, 2: model.MailOf("admin@example.com"), 3: model.MailOf("admin@example.com"), 4: model.AllMail()}},
		// an account whose address is the same placeholder as an owner's owns nothing, and sees nothing
		{"US04", false, map[int]model.Scope{1: {}, 2: model.MailOf("-"), 3: model.MailOf("-"), 4: {}}},
		{"US03", false, map[int]model.Scope{1: {}, 2: model.MailOf("  "), 3: model.MailOf("  "), 4: {}}},
	} {
		p, err := register().Resolve(ctx, c.ee)
		if err != nil {
			t.Fatal(err)
		}
		if p.Admin != c.admin || !reflect.DeepEqual(p.Mailboxes, c.want) {
			t.Errorf("%s: admin %v %+v, want %v %+v", c.ee, p.Admin, p.Mailboxes, c.admin, c.want)
		}
		sc := p.Scope()
		if sc.All || sc.Addrs != nil || !reflect.DeepEqual(sc.Mailboxes, c.want) {
			t.Errorf("%s: the scope of a page of the register is per mailbox: %+v", c.ee, sc)
		}
		for n, want := range c.want {
			if p.Owns(n) != want.All {
				t.Errorf("%s owns %d: %v", c.ee, n, p.Owns(n))
			}
		}
		if p.Owns(0) {
			t.Errorf("%s owns mailbox 0, which a register does not have", c.ee)
		}
	}
	if p, _ := register().Resolve(ctx, "US04"); !p.Scope().Nothing() {
		t.Error("an account with a placeholder sees mail")
	}
}

func TestARegisterThatCannotBeReadRefuses(t *testing.T) {
	r := register()
	r.Mailboxes = fakeBoxes{err: errors.New("down")}
	if _, err := r.Resolve(context.Background(), "OW01"); err == nil {
		t.Error("a person is let in although what they may see is not known")
	}
	if _, err := r.Resolve(context.Background(), "OW02"); !errors.Is(err, ErrNoAccount) {
		t.Errorf("an inactive account: %v", err)
	}
}

func TestOnAPageOfTheRegisterEverybodySeesWhatIsSharedWithThemWhereTheIndexHoldsShares(t *testing.T) {
	ctx := context.Background()
	r := resolver()
	r.Mailboxes = fakeBoxes{boxes: []model.Mailbox{
		{Number: 1, Schema: "ml_ow01", OwnerEmail: "owner@example.com", Mode: model.MailboxPrivate, Shares: true},
		{Number: 2, Schema: "ml_us01", OwnerEmail: "una@example.com", Mode: model.MailboxShared, Shares: true},
		{Number: 3, Schema: "ml_old", OwnerEmail: "admin@example.com", Mode: model.MailboxPrivate}, // an older index: no shares
	}}
	withKeys := func(sc model.Scope, keys ...string) model.Scope { sc.Shared = keys; return sc }
	for _, c := range []struct {
		ee   string
		want map[int]model.Scope
	}{
		{"OW01", map[int]model.Scope{1: model.AllMail(), 2: withKeys(model.MailOf("owner@example.com"), "owner@example.com", "*"), 3: {}}},
		{"US01", map[int]model.Scope{1: withKeys(model.Scope{}, "una@example.com", "*"), 2: model.AllMail(), 3: {}}},
		// an account without an address sees what is shared with everybody, and nothing else
		{"US03", map[int]model.Scope{1: withKeys(model.Scope{}, "*"), 2: withKeys(model.MailOf("  "), "*"), 3: {}}},
		{"US04", map[int]model.Scope{1: withKeys(model.Scope{}, "*"), 2: withKeys(model.MailOf("-"), "*"), 3: {}}},
	} {
		p, err := r.Resolve(ctx, c.ee)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(p.Mailboxes, c.want) {
			t.Errorf("%s: %+v, want %+v", c.ee, p.Mailboxes, c.want)
		}
		for n, sc := range p.Mailboxes {
			if p.Owns(n) != sc.All {
				t.Errorf("%s owns %d: %v", c.ee, n, p.Owns(n))
			}
		}
	}
	if p, _ := r.Resolve(ctx, "US04"); p.Scope().Nothing() || p.Admin {
		t.Error("an account with a placeholder does not see what is shared with everybody, or administers")
	}
}
