package outlook

import (
	"slices"
	"strings"

	"maillens/internal/mailhtml"
)

// attInfo is what the matching of pictures needs to know about one attachment of an item.
type attInfo struct {
	Position  int
	Name      string // the file name
	ContentID string // in the form of mailhtml.CIDKey; empty when the attachment has none
}

// matchInline says which attachments answer the pictures that the HTML refers to: by position, the references each of them
// answers (in the form of mailhtml.CIDKey). An attachment answers a reference when its content id is the reference. Mail
// that came from other programs, and old mail, has attachments without a content id (the 0.1.5 test with a real
// mailbox found a third of the pictures of an archive that way), and then Outlook itself matches by name: the reference
// image001.png@01D9... is the attachment image001.png. That is done too, but only for an attachment that has no content id,
// so that a name cannot take the place of a picture that has its own id.
func matchInline(refs []string, atts []attInfo) map[int][]string {
	out := map[int][]string{}
	byID := map[string]int{}
	for _, a := range atts {
		if a.ContentID != "" {
			if _, dup := byID[a.ContentID]; !dup {
				byID[a.ContentID] = a.Position
			}
		}
	}
	byName := map[string][]int{}
	for _, a := range atts {
		if a.ContentID == "" {
			if n := strings.ToLower(strings.TrimSpace(a.Name)); n != "" {
				byName[n] = append(byName[n], a.Position)
			}
		}
	}
	for _, ref := range refs {
		if pos, ok := byID[ref]; ok {
			out[pos] = append(out[pos], ref)
			continue
		}
		name, _, _ := strings.Cut(ref, "@")
		if ps := byName[name]; len(ps) > 0 {
			out[ps[0]] = append(out[ps[0]], ref)
		}
	}
	for pos := range out {
		slices.Sort(out[pos])
	}
	return out
}

// contentKey turns the content id of an attachment into the form that references are compared in.
func contentKey(id string) string { return mailhtml.CIDKey(id) }
