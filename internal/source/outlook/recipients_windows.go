package outlook

import (
	"context"
	"fmt"

	"maillens/internal/model"
	"maillens/internal/source"
)

// Outlook gives the address of a recipient in different ways: an SMTP address for somebody who was typed in as one, an
// Exchange distinguished name for a person of the company, and nothing for a name that never resolved. These are the
// properties that hold the SMTP address (PR_SMTP_ADDRESS, as Unicode and as 8 bit text).
var propSMTPAddress = []string{
	"http://schemas.microsoft.com/mapi/proptag/0x39FE001F",
	"http://schemas.microsoft.com/mapi/proptag/0x39FE001E",
}

// maxRecipients bounds the time one item can take: a mail to thousands of people has several COM calls per person. The
// people after the limit cannot be matched to the mail.
const maxRecipients = 2000

// smtpOfRecipient finds the SMTP address of a recipient, the cheapest way first: the Address property is the address
// itself for an SMTP recipient; the PropertyAccessor of the recipient has PR_SMTP_ADDRESS for most others; and the address
// entry of an Exchange user or a distribution list knows its primary SMTP address. It returns "" when none of them has
// one.
func smtpOfRecipient(r *obj) string {
	if a, err := r.str("Address"); err == nil {
		if s := SMTPAddress(a); s != "" {
			return s
		}
	}
	if pa, err := r.child("PropertyAccessor"); err == nil {
		defer pa.release()
		for _, tag := range propSMTPAddress {
			v, err := pa.call("GetProperty", tag)
			if err != nil {
				continue // the property is not there
			}
			text, _ := v.Value().(string)
			_ = v.Clear()
			if s := SMTPAddress(text); s != "" {
				return s
			}
		}
	}
	if ae, err := r.child("AddressEntry"); err == nil {
		defer ae.release()
		for _, method := range []string{"GetExchangeUser", "GetExchangeDistributionList"} {
			x, err := ae.callChild(method)
			if err != nil {
				continue // the entry is not of that kind
			}
			text, _ := x.str("PrimarySmtpAddress")
			x.release()
			if s := SMTPAddress(text); s != "" {
				return s
			}
		}
	}
	return ""
}

// readRecipients reads the recipient list of an item. A recipient that cannot be read at all fails the whole list: a
// shorter list would make the message invisible to somebody it is about, and the item is tried again by the next run. A kind
// of item that has no recipients (a report, a document) has an empty list, which is read.
func readRecipients(item *obj) (model.Recipients, error) {
	var out model.Recipients
	coll, err := item.child("Recipients")
	if err != nil {
		if isAbsent(err) {
			return out, nil
		}
		return out, err
	}
	defer coll.release()
	n, err := coll.count()
	if err != nil {
		return out, err
	}
	n = min(n, maxRecipients)
	class, _ := item.str("MessageClass")
	ofMeeting := isMeetingClass(class)
	for i := 1; i <= n; i++ {
		r, err := coll.at(i)
		if err != nil {
			return model.Recipients{}, fmt.Errorf("recipient %d: %w", i, err)
		}
		kind, kerr := r.integer("Type")
		name, _ := r.str("Name")
		addr := ""
		if kerr == nil {
			addr = smtpOfRecipient(r)
		}
		r.release()
		if kerr != nil {
			return model.Recipients{}, fmt.Errorf("recipient %d: %w", i, kerr)
		}
		if rec, ok := RecipientFromValues(kind, name, addr, ofMeeting); ok {
			out.List = append(out.List, rec)
		}
	}
	out.BccNames = BccNames(out.List)
	return out, nil
}

// Recipients reads the recipients of one item with their SMTP addresses.
func (s *Source) Recipients(ctx context.Context, storeKey, entryID string) (model.Recipients, error) {
	var out model.Recipients
	err := s.do(ctx, func() error {
		ref, ok := s.stores[storeKey]
		if !ok {
			return fmt.Errorf("unknown store %q", storeKey)
		}
		item, err := s.ns.callChild("GetItemFromID", entryID, ref.storeID)
		if err != nil {
			if isNotFound(err) {
				return fmt.Errorf("%w: %v", source.ErrGone, err)
			}
			return err
		}
		defer item.release()
		out, err = readRecipients(item)
		return err
	})
	return out, err
}
