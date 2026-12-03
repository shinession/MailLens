package outlook

import "context"

// readIdentity asks Outlook which account it runs: the address entry of Session.CurrentUser has the Exchange address (the
// distinguished name), and the Exchange user behind it the primary SMTP address. An account that is not an Exchange one
// (IMAP, POP) has no Exchange user, and then the SMTP address stays empty: the items of such an account carry the SMTP
// address of their sender anyway. It runs on the COM goroutine.
func readIdentity(ns *obj) Identity {
	cu, err := ns.child("CurrentUser")
	if err != nil {
		return Identity{}
	}
	defer cu.release()
	ae, err := cu.child("AddressEntry")
	if err != nil {
		return Identity{}
	}
	defer ae.release()
	var id Identity
	id.DN, _ = ae.str("Address")
	if x, err := ae.callChild("GetExchangeUser"); err == nil {
		text, _ := x.str("PrimarySmtpAddress")
		x.release()
		id.SMTP = SMTPAddress(text)
	}
	return id
}

// identity is the account of this Outlook (see Identity). An answer that is complete is kept; an incomplete one is asked
// for again at the next scan, because Outlook can be too busy to answer. It runs on the COM goroutine.
func (s *Source) identity() Identity {
	if !s.me.Known() {
		s.me = readIdentity(s.ns)
		if !s.me.Known() && !s.meNoted {
			s.meNoted = true
			s.log.Debug("Outlook does not say which address the account has: the sender of the mail it sent itself stays without an address")
		}
	}
	return s.me
}

// Identity is the account of the Outlook that is read: the address that its own sent mail should show as the sender. It is
// empty when Outlook does not tell (an account that is not an Exchange account).
func (s *Source) Identity(ctx context.Context) Identity {
	var id Identity
	_ = s.do(ctx, func() error {
		id = s.identity()
		return nil
	})
	return id
}
