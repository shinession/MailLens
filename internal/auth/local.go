package auth

import (
	"context"
	"net/http"

	"maillens/internal/access"
)

// FromThisComputer reports whether the browser that sent the request runs on the computer that runs maillens: its address,
// as ClientIP takes it (so behind a reverse proxy the address that the proxy passed on), is a loopback address or one of
// the addresses of this computer's network interfaces. What opens a window on the screen of this computer (a message in
// Outlook) is of use only to somebody who sits in front of it.
func (s *Service) FromThisComputer(r *http.Request) bool {
	a, ok := parseAddr(clientIP(r, s.set.TrustedProxies))
	if !ok {
		return false
	}
	if a.IsLoopback() {
		return true
	}
	local := s.set.LocalAddrs
	if local == nil {
		local = ownAddresses
	}
	for _, own := range local() {
		if own.WithZone("").Unmap() == a {
			return true
		}
	}
	return false
}

// PrincipalFor finds who an employee code is now: the person with what they may see, or access.ErrNoAccount when the code has
// no active account (any more). It is for a link that was made for a person and is used later without their session.
func (s *Service) PrincipalFor(ctx context.Context, ee string) (access.Principal, error) {
	return s.set.Authorizer.Resolve(ctx, ee)
}

// SameOrigin reports whether a request does not come from another site: the browser does not mark it as cross-site and its
// Origin, when it has one, names this host. A page that has no session to guard its unsafe requests with (the one that
// serves the owner of the mailbox without a sign-in) uses it, together with the X-Requested-With header (RequestedWith).
func SameOrigin(r *http.Request) bool { return sameOrigin(r) }
