package outlook

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"maillens/internal/mailhtml"
	"maillens/internal/source"
)

// propAttachContentID is PR_ATTACH_CONTENT_ID: the id that the HTML of the mail uses to refer to the attachment (cid:...).
const propAttachContentID = "http://schemas.microsoft.com/mapi/proptag/0x3712001F"

// olFormatPlain is Outlook's OlBodyFormat for a plain text item. The others are 1 olFormatPlain, 2 olFormatHTML and
// 3 olFormatRichText; an item that has none yet (0, a draft) is read as HTML.
const olFormatPlain = 1

// attachmentContentID returns the content id of an attachment in the form of mailhtml.CIDKey, or "" when it has none.
func attachmentContentID(a *obj) string {
	pa, err := a.child("PropertyAccessor")
	if err != nil {
		return ""
	}
	defer pa.release()
	v, err := pa.call("GetProperty", propAttachContentID)
	if err != nil {
		return "" // Outlook answers with an error for a property that is not there
	}
	defer func() { _ = v.Clear() }()
	s, _ := v.Value().(string)
	return contentKey(s)
}

// Display reads an item as it is shown: its HTML, its recipients, and the pictures that its HTML refers to (see
// source.Source). The HTML of an HTML or rich text item is what Outlook gives as HTMLBody; a plain text item has none, and
// neither does an item of a kind without that member (a meeting request, a report: items.go), which is shown as text.
func (s *Source) Display(ctx context.Context, storeKey, entryID string, want func(source.InlineImage) (string, bool)) (source.Display, error) {
	var out source.Display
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
		out, err = s.display(item, want)
		return err
	})
	return out, err
}

// display is Display for an open item. It runs on the COM goroutine.
func (s *Source) display(item *obj, want func(source.InlineImage) (string, bool)) (source.Display, error) {
	var out source.Display
	format, err := item.integer("BodyFormat")
	switch {
	case err != nil && isAbsent(err):
		format = olFormatPlain
	case err != nil:
		return out, err
	}
	if format != olFormatPlain {
		html, err := item.str("HTMLBody")
		switch {
		case err != nil && isAbsent(err):
			format = olFormatPlain // a meeting item says that it is HTML and has no way to give it
		case err != nil:
			return out, fmt.Errorf("read the HTML of the item: %w", err)
		}
		out.HTML = html
	}
	out.Format = int(format)
	// The recipients are read again on this visit: the list to show needs their names with their addresses, which the
	// index only kept as a list of addresses. A list that cannot be read is no reason to lose the HTML.
	if rs, rerr := readRecipients(item); rerr == nil {
		out.Recipients, out.RecipientsRead = rs, true
	} else {
		s.log.Debug("the recipients are not available", "error", rerr)
	}
	if out.HTML == "" {
		return out, nil
	}
	refs := mailhtml.CIDRefs(out.HTML)
	if len(refs) == 0 {
		return out, nil
	}
	out.Inline, err = s.pictures(item, refs, want)
	return out, err
}

// pictures finds the attachments that answer the references of the HTML and saves the ones that want accepts.
func (s *Source) pictures(item *obj, refs []string, want func(source.InlineImage) (string, bool)) ([]source.InlineOutcome, error) {
	atts, err := item.child("Attachments")
	if err != nil {
		return nil, err
	}
	defer atts.release()
	n, err := atts.count()
	if err != nil {
		return nil, err
	}
	infos := make([]attInfo, 0, n)
	details := map[int]source.InlineImage{}
	for i := 1; i <= n; i++ {
		a, err := atts.at(i)
		if err != nil {
			return nil, fmt.Errorf("attachment %d: %w", i, err)
		}
		name, _ := a.str("FileName")
		if strings.TrimSpace(name) == "" {
			name, _ = a.str("DisplayName")
		}
		size, _ := a.integer("Size")
		kind, _ := a.integer("Type")
		id := attachmentContentID(a)
		a.release()
		infos = append(infos, attInfo{Position: i, Name: name, ContentID: id})
		details[i] = source.InlineImage{Position: i, FileName: name, Size: size, Kind: attachmentKind(kind), ContentID: id}
	}
	matches := matchInline(refs, infos)
	positions := make([]int, 0, len(matches))
	for p := range matches {
		positions = append(positions, p)
	}
	sort.Ints(positions)

	var out []source.InlineOutcome
	for _, p := range positions {
		img := details[p]
		img.Refs = matches[p]
		o := source.InlineOutcome{InlineImage: img}
		if img.Kind == source.AttachFile { // a link, an embedded item or an OLE object has no picture to save
			if dest, save := want(img); save {
				a, err := atts.at(p)
				if err != nil {
					o.Err = err
				} else {
					v, err := a.call("SaveAsFile", dest)
					a.release()
					if err != nil {
						o.Err = err
					} else {
						_ = v.Clear()
						o.Saved, o.Dest = true, dest
					}
				}
			}
		}
		out = append(out, o)
	}
	return out, nil
}
