// Package client is the client of maillens (docs/client.md): a maillens.exe without a config file, on the computer of a
// person, that signs in to a page of the database, sets the person's mailbox up there, and keeps it in sync from their
// Outlook with the engine of "maillens sync", writing through the interface of the page (internal/ingest) instead of
// straight into PostgreSQL. It shows itself in a window (window_windows.go), whose page this package serves on the
// loopback interface (ui.go), and keeps its settings in the profile of the person (settings.go).
package client

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"maillens/internal/auth"
	"maillens/internal/ingest"
	"maillens/internal/model"
	"maillens/internal/store"
)

// The errors of the page that the client acts on.
var (
	// ErrSignedOut means that the page no longer takes the token (it ended, was taken back, or the account is off): the
	// person signs in again.
	ErrSignedOut = errors.New("the sign-in of this computer ended: sign in again")
	// ErrNotAllowed means that the account may not sync a mailbox with the client (clients.allowed of the page).
	ErrNotAllowed = errors.New("this account may not sync a mailbox with the client: ask the administrator of the page")
	// ErrLease means that the lease of the sync lock ended: the run stops and the next one takes the lock again.
	ErrLease = errors.New("the lease of the sync lock ended")
	// ErrNoMailbox means that the mailbox is not set up on the page (any more).
	ErrNoMailbox = errors.New("the mailbox is not set up on the page")
	// ErrOff means that the page accepts no clients.
	ErrOff = errors.New("the page accepts no clients")
)

// PageError is any other answer of the page that is not a success: its text and code.
type PageError struct {
	Status int
	Code   string
	Text   string
}

func (e *PageError) Error() string {
	if e.Text != "" {
		return e.Text
	}
	return fmt.Sprintf("the page answered %d", e.Status)
}

// MailError is a mail the page did not send for the notice of unread mail (ingest.CodeMail, CodeTooMany, CodeNoNotices).
// It says what that means for the mails, as the errors of the mailer do (hook.Relay).
type MailError struct {
	Code    string
	Text    string
	Trouble bool // the mail server of the page, its settings or its limits are to blame, not the mails
	Login   bool // the mail server refused the login for good
}

func (e *MailError) Error() string       { return e.Text }
func (e *MailError) ServerTrouble() bool { return e.Trouble }
func (e *MailError) LoginRefused() bool  { return e.Login }

// Remote talks to a page: the sign-in, the mailbox, and the store operations of a sync (it is the store.Writer of the
// engine).
type Remote struct {
	base    string // http(s)://host[:port]/<base path>, without a slash at the end
	hc      *http.Client
	version string
	host    string
	lang    string

	mu    sync.Mutex
	token string
	lease string
}

var _ store.Writer = (*Remote)(nil)

// NormalizeServer checks the address of a page and returns it without a slash at the end. A page is http or https, with
// a host, and may sit below a path (/maillens).
func NormalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("the address of the page is empty")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q is not the address of a page (for example http://server/maillens)", s)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.Scheme + "://" + u.Host + u.Path, nil
}

// NewRemote makes the client of the page at base (NormalizeServer). host and version say which computer and program
// ask; lang is the language of the texts of the page ("en" or "zh").
func NewRemote(base, host, version, lang string) *Remote {
	jar, _ := cookiejar.New(nil)
	return &Remote{
		base: base, version: version, host: host, lang: lang,
		hc: &http.Client{Jar: jar, Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// Base is the address of the page.
func (c *Remote) Base() string { return c.base }

// SetToken sets the token the requests carry.
func (c *Remote) SetToken(t string) {
	c.mu.Lock()
	c.token = t
	c.mu.Unlock()
}

func (c *Remote) bearer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

// do sends a request and reads the answer into out (JSON); a body that is not nil goes as JSON, packed when it is large.
func (c *Remote) do(ctx context.Context, method, path string, body any, out any, hdr map[string]string) error {
	var rd io.Reader
	packed := false
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		if len(b) > 64<<10 {
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			_, _ = zw.Write(b)
			_ = zw.Close()
			b, packed = buf.Bytes(), true
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if packed {
			req.Header.Set("Content-Encoding", "gzip")
		}
	}
	c.headers(req)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("the page cannot be reached: %w", err)
	}
	defer resp.Body.Close()
	return answer(resp, out)
}

func (c *Remote) headers(req *http.Request) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Requested-With", auth.RequestedWith)
	req.Header.Set("User-Agent", "maillens-client/"+c.version)
	if c.lang != "" {
		req.Header.Set("Accept-Language", c.lang)
	}
	if t := c.bearer(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	c.mu.Lock()
	if c.lease != "" {
		req.Header.Set(ingest.LeaseHeader, c.lease)
	}
	c.mu.Unlock()
}

// answer reads a response: the JSON of a success into out, else the error it stands for.
func answer(resp *http.Response, out any) error {
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<30))
	if err != nil {
		return fmt.Errorf("read the answer of the page: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || len(b) == 0 {
			return nil
		}
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("the answer of the page cannot be read (is the address the one of a MailLens page?): %w", err)
		}
		return nil
	}
	var e ingest.Error
	_ = json.Unmarshal(b, &e)
	switch e.Code {
	case ingest.CodeUnauthorized:
		return ErrSignedOut
	case ingest.CodeNotAllowed:
		return ErrNotAllowed
	case ingest.CodeLease:
		return ErrLease
	case ingest.CodeNoMailbox:
		return ErrNoMailbox
	case ingest.CodeOff:
		return ErrOff
	case ingest.CodeLocked:
		return store.ErrLocked
	case ingest.CodeNotFound:
		return store.ErrNotFound
	case ingest.CodeMismatch:
		return &store.MailboxMismatch{Bound: e.Bound, Got: e.Got}
	case ingest.CodeMail:
		return &MailError{Code: e.Code, Text: e.Error, Trouble: e.Trouble, Login: e.Login}
	case ingest.CodeTooMany, ingest.CodeNoNotices:
		return &MailError{Code: e.Code, Text: e.Error, Trouble: true} // the mails wait: the page will take them later, or never
	}
	if e.Code == "" && e.Error == "" && resp.StatusCode == http.StatusNotFound {
		return &PageError{Status: resp.StatusCode, Code: "", Text: "the page does not know this request: is it a MailLens page of version 0.3.2 or later (0.3.3 for the notice of unread mail)?"}
	}
	if e.Code == "" && resp.StatusCode == http.StatusRequestEntityTooLarge {
		return &PageError{Status: resp.StatusCode, Code: ingest.CodeTooLarge, Text: "the request is larger than the page (or its reverse proxy) takes"}
	}
	return &PageError{Status: resp.StatusCode, Code: e.Code, Text: e.Error}
}

// ---- before and during the sign-in -----------------------------------------------------------------------------------

// Hello asks the page what it offers.
func (c *Remote) Hello(ctx context.Context) (ingest.Hello, error) {
	var h ingest.Hello
	err := c.do(ctx, http.MethodGet, strings.TrimSuffix(ingest.Path, "/")+"/hello", nil, &h, nil)
	return h, err
}

// SignIn signs in with an account and a password, as the login page of the page does. The session stays in the client
// until Token trades it for a token.
func (c *Remote) SignIn(ctx context.Context, user, password string) error {
	return c.do(ctx, http.MethodPost, "/auth/login", map[string]string{"username": user, "password": password}, nil, nil)
}

// SSOStart starts the Windows sign-in: the person opens url in their browser, and SSOPoll says how it went.
func (c *Remote) SSOStart(ctx context.Context) (flow, loginURL string, err error) {
	var out struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if err := c.do(ctx, http.MethodPost, "/auth/sso/start", map[string]string{}, &out, nil); err != nil {
		return "", "", err
	}
	u, err := url.Parse(out.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", errors.New("the page gave no address of a Windows sign-in")
	}
	return out.Token, out.URL, nil
}

// SSOPoll asks how the Windows sign-in of the flow went: pending, ok (the session is there), or why it failed.
func (c *Remote) SSOPoll(ctx context.Context, flow string) (string, error) {
	var out struct {
		Status string `json:"status"`
	}
	err := c.do(ctx, http.MethodPost, "/auth/sso/poll", map[string]string{"token": flow}, &out, nil)
	return out.Status, err
}

// Token trades the session of the sign-in for a token of this computer, and ends the session: the client keeps the
// token, not the session.
func (c *Remote) Token(ctx context.Context) (ingest.TokenAnswer, error) {
	var out ingest.TokenAnswer
	err := c.do(ctx, http.MethodPost, strings.TrimSuffix(ingest.Path, "/")+"/token", ingest.TokenRequest{Host: c.host, Version: c.version}, &out, nil)
	if err == nil {
		_ = c.do(ctx, http.MethodPost, "/auth/logout", nil, nil, nil) // the session is no longer needed
		c.SetToken(out.Token)
	}
	return out, err
}

// Revoke ends the token of this computer on the page (sign out).
func (c *Remote) Revoke(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, strings.TrimSuffix(ingest.Path, "/")+"/token/revoke", map[string]string{}, nil, nil)
}

// ---- the mailbox -------------------------------------------------------------------------------------------------------

// Mailbox is the mailbox of the person in the register of the page, as it is.
func (c *Remote) Mailbox(ctx context.Context) (ingest.Mailbox, error) {
	var m ingest.Mailbox
	err := c.do(ctx, http.MethodGet, strings.TrimSuffix(ingest.Path, "/")+"/mailbox", nil, &m, nil)
	return m, err
}

// SetupMailbox sets the mailbox of the person up on the page (and says which computer and version sync it).
func (c *Remote) SetupMailbox(ctx context.Context, req ingest.MailboxRequest) (ingest.Mailbox, error) {
	req.Host, req.Version = c.host, c.version
	var m ingest.Mailbox
	err := c.do(ctx, http.MethodPost, strings.TrimSuffix(ingest.Path, "/")+"/mailbox", req, &m, nil)
	return m, err
}

// ---- the store operations ------------------------------------------------------------------------------------------------

func (c *Remote) op(ctx context.Context, name string, args, out any) error {
	return c.do(ctx, http.MethodPost, strings.TrimSuffix(ingest.Path, "/")+"/store/"+name, args, out, nil)
}

// Lock takes the sync lock of the index on the page and keeps its lease while the run lasts; release gives it back.
func (c *Remote) Lock(ctx context.Context) (func(), error) {
	c.mu.Lock()
	c.lease = ""
	c.mu.Unlock()
	var a ingest.LeaseAnswer
	if err := c.op(ctx, ingest.OpLock, map[string]string{}, &a); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.lease = a.Lease
	c.mu.Unlock()
	return keepLease(a.Seconds, func(ctx context.Context) error {
		return c.op(ctx, ingest.OpRenew, map[string]string{}, nil)
	}, func(ctx context.Context) {
		_ = c.op(ctx, ingest.OpUnlock, map[string]string{}, nil)
		c.mu.Lock()
		c.lease = ""
		c.mu.Unlock()
	}), nil
}

// keepLease renews a lease of the page (it lasts seconds after its last use) while it is held: a long read from Outlook
// must not end it. The function it returns stops the renewal and gives the lease back with unlock, once.
func keepLease(seconds int, renew func(context.Context) error, unlock func(context.Context)) func() {
	every := time.Duration(seconds) * time.Second / 3
	if every < 5*time.Second {
		every = 5 * time.Second
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				_ = renew(rctx)
				cancel()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
			rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			unlock(rctx)
			cancel()
		})
	}
}

// noticeOp is an operation of the notice of unread mail, under the lease of the lock of the notice (not the one of the
// sync, which the same request would carry otherwise).
func (c *Remote) noticeOp(ctx context.Context, name string, args, out any, lease string) error {
	return c.do(ctx, http.MethodPost, strings.TrimSuffix(ingest.Path, "/")+"/notice/"+name, args, out, map[string]string{ingest.LeaseHeader: lease})
}

func (c *Remote) BindMailbox(ctx context.Context, mailboxKey string, bind bool) error {
	return c.op(ctx, ingest.OpBindMailbox, ingest.BindArgs{MailboxKey: mailboxKey, Bind: bind}, nil)
}

func (c *Remote) Known(ctx context.Context, storeKey string) (map[string]model.Known, error) {
	out := map[string]model.Known{}
	err := c.op(ctx, ingest.OpKnown, ingest.StoreArgs{StoreKey: storeKey}, &out)
	return out, err
}

func (c *Remote) FolderCounts(ctx context.Context, storeKey string) (map[string]int, error) {
	out := map[string]int{}
	err := c.op(ctx, ingest.OpFolderCounts, ingest.StoreArgs{StoreKey: storeKey}, &out)
	return out, err
}

func (c *Remote) Upsert(ctx context.Context, msgs []model.Message) error {
	return c.op(ctx, ingest.OpUpsert, msgs, nil)
}

func (c *Remote) UpdateMeta(ctx context.Context, ups []model.MetaUpdate) error {
	return c.op(ctx, ingest.OpUpdateMeta, ups, nil)
}

func (c *Remote) UpdateSenders(ctx context.Context, ups []model.SenderUpdate) error {
	return c.op(ctx, ingest.OpUpdateSenders, ups, nil)
}

func (c *Remote) Move(ctx context.Context, mvs []model.MoveUpdate) error {
	return c.op(ctx, ingest.OpMove, mvs, nil)
}

func (c *Remote) Delete(ctx context.Context, ids []int64) error {
	return c.op(ctx, ingest.OpDelete, ids, nil)
}

func (c *Remote) RecordRun(ctx context.Context, r model.RunRecord) error {
	return c.op(ctx, ingest.OpRecordRun, r, nil)
}

func (c *Remote) ScanStates(ctx context.Context, storeKey string) (map[string]model.ScanState, error) {
	out := map[string]model.ScanState{}
	err := c.op(ctx, ingest.OpScanStates, ingest.StoreArgs{StoreKey: storeKey}, &out)
	return out, err
}

func (c *Remote) SaveScanStates(ctx context.Context, storeKey string, states []model.ScanState, forget []string) error {
	return c.op(ctx, ingest.OpSaveScanStates, ingest.SaveScanStatesArgs{StoreKey: storeKey, States: states, Forget: forget}, nil)
}

func (c *Remote) HeldElsewhere(ctx context.Context, storeKey string, items []model.Meta) (map[string]bool, error) {
	out := map[string]bool{}
	err := c.op(ctx, ingest.OpHeldElsewhere, ingest.HeldElsewhereArgs{StoreKey: storeKey, Items: items}, &out)
	return out, err
}

func (c *Remote) HeldAsTwin(ctx context.Context, storeKey string, items []model.Twin) (map[string]bool, error) {
	out := map[string]bool{}
	err := c.op(ctx, ingest.OpHeldAsTwin, ingest.HeldAsTwinArgs{StoreKey: storeKey, Items: items}, &out)
	return out, err
}

func (c *Remote) PendingAttachments(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	var out []model.PendingMessage
	err := c.op(ctx, ingest.OpPendingAttachments, ingest.StoreArgs{StoreKey: storeKey, Retry: retry}, &out)
	return out, err
}

func (c *Remote) SaveAttachments(ctx context.Context, messageID int64, rows []model.AttachmentRow) error {
	return c.op(ctx, ingest.OpSaveAttachments, ingest.SaveAttachmentsArgs{MessageID: messageID, Rows: rows}, nil)
}

func (c *Remote) PendingRecipients(ctx context.Context, storeKey string) ([]model.PendingMessage, error) {
	var out []model.PendingMessage
	err := c.op(ctx, ingest.OpPendingRecipients, ingest.StoreArgs{StoreKey: storeKey}, &out)
	return out, err
}

func (c *Remote) SaveRecipients(ctx context.Context, messageID int64, u model.RecipientsUpdate) error {
	return c.op(ctx, ingest.OpSaveRecipients, ingest.SaveRecipientsArgs{MessageID: messageID, Update: u}, nil)
}

func (c *Remote) PendingContent(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	var out []model.PendingMessage
	err := c.op(ctx, ingest.OpPendingContent, ingest.StoreArgs{StoreKey: storeKey, Retry: retry}, &out)
	return out, err
}

func (c *Remote) SaveContent(ctx context.Context, messageID int64, u model.ContentUpdate) error {
	return c.op(ctx, ingest.OpSaveContent, ingest.SaveContentArgs{MessageID: messageID, Update: u}, nil)
}
