package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"maillens/internal/access"
)

func TestTheBrowserIsOnThisComputerWhenItsAddressIsOneOfTheAddressesOfThisComputer(t *testing.T) {
	own := func(s *Settings) {
		s.LocalAddrs = func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1"), netip.MustParseAddr("192.0.2.44"), netip.MustParseAddr("fe80::1")}
		}
	}
	r := newRig(t, own)
	at := func(peer string, forwarded ...string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "/maillens/page", nil)
		req.RemoteAddr = peer
		for _, f := range forwarded {
			req.Header.Add("X-Forwarded-For", f)
		}
		return req
	}
	for name, c := range map[string]struct {
		req  *http.Request
		want bool
	}{
		"a browser that talks to the program on loopback": {at("127.0.0.1:50000"), true},
		"the same on IPv6": {at("[::1]:50000"), true},
		"the same, as an IPv4 address mapped into IPv6":        {at("[::ffff:127.0.0.1]:50000"), true},
		"the address of this computer, not as loopback":        {at("192.0.2.44:50000"), true},
		"behind the proxy on this computer, browser here":      {at("127.0.0.1:41000", "192.0.2.44"), true},
		"behind the proxy, the browser said it is on loopback": {at("127.0.0.1:41000", "127.0.0.1"), true},
		"behind the proxy, another computer":                   {at("127.0.0.1:41000", "198.51.100.7"), false},
		"another computer directly":                            {at("198.51.100.7:50000"), false},
		"another computer that claims to be this one":          {at("198.51.100.7:50000", "192.0.2.44"), false},
		"the left side of the header is not believed":          {at("127.0.0.1:41000", "192.0.2.44", "198.51.100.7"), false},
		"a chain through a second proxy that is this computer": {at("127.0.0.1:41000", "198.51.100.7", "127.0.0.1"), false},
		"an address that is no address":                        {at("pipe"), false},
		"a header that is no address":                          {at("127.0.0.1:41000", "not-an-address"), true}, // nothing is believed: the proxy itself, which is this computer
	} {
		if got := r.svc.FromThisComputer(c.req); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	// without the list of the tests, the addresses are those of the network interfaces: loopback is always among them
	plain := newRig(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:1"
	if !plain.svc.FromThisComputer(req) {
		t.Error("loopback is this computer")
	}
	req.RemoteAddr = "198.51.100.7:1"
	if plain.svc.FromThisComputer(req) {
		t.Error("a documentation address is not")
	}
}

func TestThePersonOfAnEmployeeCodeIsFoundAsTheyAreNow(t *testing.T) {
	r := newRig(t, nil)
	p, err := r.svc.PrincipalFor(context.Background(), "AN01A01")
	if err != nil || !p.Admin || p.EE != "AN01A01" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := r.svc.PrincipalFor(context.Background(), "NOBODY"); !errors.Is(err, access.ErrNoAccount) {
		t.Errorf("an account that is not there: %v", err)
	}
	r.az.remove("AB12C34")
	if _, err := r.svc.PrincipalFor(context.Background(), "AB12C34"); !errors.Is(err, access.ErrNoAccount) {
		t.Errorf("an account that was switched off: %v", err)
	}
	r.az.unavailable = true
	if _, err := r.svc.PrincipalFor(context.Background(), "AN01A01"); err == nil || errors.Is(err, access.ErrNoAccount) {
		t.Errorf("when the accounts cannot be read that is not 'no account': %v", err)
	}
}

func TestSameOriginIsWhatTheGuardUses(t *testing.T) {
	req := func(origin, site string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Host = "mail.example.com"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		return r
	}
	for name, c := range map[string]struct {
		r    *http.Request
		want bool
	}{
		"no origin (a script of the page on the same host)": {req("", ""), true},
		"the same host":               {req("http://mail.example.com", "same-origin"), true},
		"another host":                {req("http://evil.example", ""), false},
		"the browser says cross-site": {req("", "cross-site"), false},
		"a sandboxed page":            {req("null", ""), false},
	} {
		if got := SameOrigin(c.r); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
