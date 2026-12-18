// Package fake is an Outlook made of a JSON file, for tests of the sync without Outlook: the integration tests of the
// client, and a build of maillens.exe with the tag e2efake that reads its mailbox from the file named by MAILLENS_FAKE_OUTLOOK
// (internal/client). The file is read again at the start of every run (Stores), so a test can add mail between two runs.
// A release never contains it.
package fake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"maillens/internal/model"
	"maillens/internal/source"
)

// Data is the content of the file: the stores, their folders and the items, and for the notice of unread mail the path of
// the Inbox of the primary mailbox and the address of the account.
type Data struct {
	Stores  []source.Store  `json:"stores"`
	Folders []source.Folder `json:"folders"`
	Items   []Item          `json:"items"`
	Inbox   string          `json:"inbox,omitempty"`
	Own     string          `json:"own,omitempty"`
}

// Item is a mail: what the scan of its folder sees, its text, recipients, attachments and HTML.
type Item struct {
	Meta        model.Meta        `json:"meta"`
	Body        string            `json:"body"`
	Recipients  []model.Recipient `json:"recipients"`
	BccNames    string            `json:"bcc_names"`
	Attachments []File            `json:"attachments"`
	HTML        string            `json:"html"`
}

// File is an attachment of an item.
type File struct {
	Position int    `json:"position"`
	FileName string `json:"file_name"`
	Data     []byte `json:"data"`
}

// Source is the fake Outlook.
type Source struct {
	path string

	mu sync.Mutex
	d  Data
}

var (
	_ source.Source  = (*Source)(nil)
	_ source.Watcher = (*Source)(nil)
)

// New is an Outlook that holds d.
func New(d Data) *Source { return &Source{d: d} }

// Load is an Outlook that reads the file at path, now and at the start of every run.
func Load(path string) (*Source, error) {
	s := &Source{path: path}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Source) reload() error {
	if s.path == "" {
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("the fake Outlook: %w", err)
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("the fake Outlook %s: %w", s.path, err)
	}
	s.mu.Lock()
	s.d = d
	s.mu.Unlock()
	return nil
}

// Set replaces what the Outlook holds.
func (s *Source) Set(d Data) {
	s.mu.Lock()
	s.d = d
	s.mu.Unlock()
}

func (s *Source) item(entryID string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.d.Items {
		if it.Meta.EntryID == entryID {
			return it, true
		}
	}
	return Item{}, false
}

func (s *Source) Stores(context.Context) ([]source.Store, error) {
	if err := s.reload(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]source.Store(nil), s.d.Stores...), nil
}

func (s *Source) Folders(_ context.Context, st source.Store) ([]source.Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []source.Folder
	for _, f := range s.d.Folders {
		if f.StoreKey == st.Key {
			out = append(out, f)
		}
	}
	return out, nil
}

func (s *Source) ListMeta(_ context.Context, f source.Folder, opt source.ListOptions, fn func(model.Meta) error) error {
	s.mu.Lock()
	var items []model.Meta
	for _, it := range s.d.Items {
		if it.Meta.FolderPath == f.Path && (opt.ModifiedSince.IsZero() || it.Meta.ModifiedAt.After(opt.ModifiedSince)) {
			items = append(items, it.Meta)
		}
	}
	s.mu.Unlock()
	for _, m := range items {
		if err := fn(m); err != nil {
			if errors.Is(err, source.ErrStop) {
				return nil
			}
			return err
		}
	}
	return nil
}

func (s *Source) Count(_ context.Context, f source.Folder) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, it := range s.d.Items {
		if it.Meta.FolderPath == f.Path {
			n++
		}
	}
	return n, nil
}

func (s *Source) Fetch(_ context.Context, _, entryID string, _ bool) (model.Content, error) {
	it, ok := s.item(entryID)
	if !ok {
		return model.Content{}, source.ErrGone
	}
	names := make([]string, 0, len(it.Attachments))
	for _, a := range it.Attachments {
		names = append(names, a.FileName)
	}
	return model.Content{Body: it.Body, AttachmentNames: strings.Join(names, "; "), Recipients: it.Recipients, BccNames: it.BccNames, RecipientsRead: true}, nil
}

func (s *Source) Attachments(_ context.Context, _, entryID string, want func(source.Attachment) (string, bool)) ([]source.AttachmentOutcome, error) {
	it, ok := s.item(entryID)
	if !ok {
		return nil, source.ErrGone
	}
	var out []source.AttachmentOutcome
	for _, a := range it.Attachments {
		att := source.Attachment{Position: a.Position, FileName: a.FileName, Size: int64(len(a.Data)), Kind: source.AttachFile}
		o := source.AttachmentOutcome{Attachment: att}
		if dest, save := want(att); save {
			if err := os.WriteFile(dest, a.Data, 0o600); err != nil {
				o.Err = err
			} else {
				o.Saved, o.Dest = true, dest
			}
		}
		out = append(out, o)
	}
	return out, nil
}

func (s *Source) Recipients(_ context.Context, _, entryID string) (model.Recipients, error) {
	it, ok := s.item(entryID)
	if !ok {
		return model.Recipients{}, source.ErrGone
	}
	return model.Recipients{List: it.Recipients, BccNames: it.BccNames}, nil
}

func (s *Source) Display(_ context.Context, _, entryID string, _ func(source.InlineImage) (string, bool)) (source.Display, error) {
	it, ok := s.item(entryID)
	if !ok {
		return source.Display{}, source.ErrGone
	}
	d := source.Display{Format: 1, Recipients: model.Recipients{List: it.Recipients, BccNames: it.BccNames}, RecipientsRead: true}
	if it.HTML != "" {
		d.Format, d.HTML = 2, it.HTML
	}
	return d, nil
}

func (s *Source) Close() error { return nil }

// Inbox is the folder Data.Inbox of the primary mailbox (source.ErrNoStore without one).
func (s *Source) Inbox(context.Context) (source.Folder, error) {
	if err := s.reload(); err != nil {
		return source.Folder{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.d.Folders {
		if f.Path == s.d.Inbox {
			for _, st := range s.d.Stores {
				if st.Key == f.StoreKey && st.Kind == "mailbox" {
					return f, nil
				}
			}
		}
	}
	return source.Folder{}, source.ErrNoStore
}

// Unread says whether the item is unread now (Meta.Unread of the file as it is now).
func (s *Source) Unread(_ context.Context, _, entryID string) (bool, error) {
	if err := s.reload(); err != nil {
		return false, err
	}
	it, ok := s.item(entryID)
	if !ok {
		return false, source.ErrGone
	}
	return it.Meta.Unread, nil
}

// OwnAddress is Data.Own in lower case.
func (s *Source) OwnAddress(context.Context) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.ToLower(s.d.Own)
}
