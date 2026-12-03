package web

import (
	"context"
	"strings"
	"time"

	"maillens/internal/access"
	"maillens/internal/model"
)

// People finds the employee codes of the people behind e-mail addresses, so that the page can show their photos
// (internal/accounts implements it). The keys of the answer are model.NormalizeAddress forms. It is for show only: it has
// no say in who may see which mail.
type People interface {
	EEsByEmail(ctx context.Context, emails []string) (map[string]string, error)
}

// personDTO is a person of a message as the page shows them: a photo on the left, the name above the address.
type personDTO struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	EE    string `json:"ee,omitempty"` // where the photo is; empty for somebody the accounts do not know
}

// photoCodes finds the employee codes behind addresses. It is a convenience: without a photo address, without a source of
// people, or when the lookup fails, the page shows initials and nothing else changes.
func (s *Server) photoCodes(ctx context.Context, who access.Principal, emails []string) map[string]string {
	if s.opt.People == nil || s.opt.PhotoURLTemplate == "" {
		return nil
	}
	var want []string
	seen := map[string]bool{}
	for _, e := range emails {
		if e = model.NormalizeAddress(e); model.ValidAddress(e) && !seen[e] {
			seen[e] = true
			want = append(want, e)
		}
	}
	if len(want) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := s.opt.People.EEsByEmail(ctx, want)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the people behind the addresses could not be looked up: photos are not shown", "ee", who.EE, "error", err)
		}
		return nil
	}
	return found
}

// person builds the person of an address with the code that was found for it.
func person(codes map[string]string, name, email string) personDTO {
	p := personDTO{Name: strings.TrimSpace(name), Email: strings.TrimSpace(email)}
	if codes != nil && model.ValidAddress(p.Email) {
		p.EE = codes[model.NormalizeAddress(p.Email)]
	}
	return p
}

// namesOnly makes persons of a list of display names ("Jane Doe; Bob Roe"), for a message whose recipients were not read
// with their addresses yet.
func namesOnly(list string) []personDTO {
	out := []personDTO{}
	for _, n := range strings.Split(list, ";") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, personDTO{Name: n})
		}
	}
	return out
}

// recipientLists splits the recipients of a message into the people the page shows. To and Cc are known to everybody who
// can see the message (they got them with it). The Bcc list is the owner's: the owner of the mailbox sees everybody in it,
// anybody else only themselves, and only when they were in it, so whoever else was in the list stays unknown to them.
func recipientLists(who access.Principal, m model.Message) (to, cc, bcc []personDTO, addrs []string) {
	to, cc, bcc = []personDTO{}, []personDTO{}, []personDTO{}
	mine := ""
	if !who.Admin && who.HasAddress() {
		mine = model.NormalizeAddress(who.Email)
	}
	for _, r := range m.RecipientList {
		p := personDTO{Name: strings.TrimSpace(r.Name), Email: strings.TrimSpace(r.Address)}
		switch r.Kind {
		case model.RcptTo:
			to = append(to, p)
		case model.RcptCc:
			cc = append(cc, p)
		case model.RcptBcc:
			if who.Admin || (mine != "" && model.NormalizeAddress(r.Address) == mine) {
				bcc = append(bcc, p)
			} else {
				continue
			}
		default:
			continue
		}
		addrs = append(addrs, p.Email)
	}
	if len(m.RecipientList) > 0 {
		return to, cc, bcc, addrs
	}
	// not read with their addresses yet: the names that the index has, and for the Bcc list what the person may see of it
	to, cc = namesOnly(m.ToNames), namesOnly(m.CcNames)
	switch {
	case who.Admin:
		bcc = namesOnly(m.BccNames)
	default:
		if own := visibleBcc(who, m); own != "" {
			bcc = []personDTO{{Name: strings.TrimSpace(who.Name), Email: own}}
			addrs = append(addrs, own)
		}
	}
	return to, cc, bcc, addrs
}
