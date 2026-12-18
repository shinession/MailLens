// Package ingest is the interface through which the client of maillens (docs/client.md) syncs a mailbox: a maillens.exe
// without a config file, on the computer of a person, reads their Outlook with the same engine as "maillens sync" and
// writes through a page of the database instead of straight into PostgreSQL. This file is what both sides agree on; the
// page side is server.go, the client side is internal/client.
//
// Every request but the hello carries the token of the client (Authorization: Bearer). The writes of a sync come one by
// one, as the engine makes them (store.Writer), under a lease: the sync lock of the index, which the page holds for the
// client while it keeps using it. The page decides the schema (from the employee code of the token), the owner of the
// mailbox (the address of the account) and how the sync behaves (Policy); the client decides nothing of that.
package ingest

import (
	"net/http"
	"time"

	"maillens/internal/model"
)

// APIVersion changes whenever a request or an answer changes in a way the other side would misread. A client and a page
// of different versions do not talk: the client updates itself to the program of the page first.
const APIVersion = 1

// Path is where the interface lives, below the base path of the page.
const Path = "/api/client/"

// LeaseHeader carries the lease of the sync lock with every request of a sync.
const LeaseHeader = "X-MailLens-Lease"

// The headers of the program a page offers its clients (GET program).
const (
	VersionHeader = "X-MailLens-Version"
	SHA256Header  = "X-MailLens-SHA256"
)

// Hello is what a page says about itself before anybody signs in (GET hello).
type Hello struct {
	API      int    `json:"api"`
	Version  string `json:"version"`
	Clients  bool   `json:"clients"`  // the page accepts clients (clients.enabled)
	Password bool   `json:"password"` // sign-in with an account and a password
	SSO      bool   `json:"sso"`      // the Windows sign-in
	Server   bool   `json:"server"`   // the page keeps the attachments of clients (clients.attachments_dir)
	Notices  bool   `json:"notices"`  // the page sends the notice of unread mail of a client that asks it to (clients.notices, smtp)
}

// TokenRequest is the body of POST token: a client that signed in with a session of the page trades it for a token.
type TokenRequest struct {
	Host    string `json:"host"`
	Version string `json:"version"`
}

// TokenAnswer is the token and who it belongs to.
type TokenAnswer struct {
	Token  string `json:"token"`
	EE     string `json:"ee"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Schema string `json:"schema"`
}

// The places a client keeps the attachments of its mailbox.
const (
	AttachServer = "server" // uploaded to the page, which keeps them in clients.attachments_dir
	AttachFolder = "folder" // in a folder of the client's choice; the pages find it at the path the client names
	AttachNone   = "none"   // not kept
)

// MailboxRequest is the body of POST mailbox: the client starts (or starts again) to sync the mailbox of its person.
type MailboxRequest struct {
	Name        string `json:"name"`        // how the pages call the mailbox
	Mode        string `json:"mode"`        // model.MailboxShared or model.MailboxPrivate
	Attachments string `json:"attachments"` // AttachServer, AttachFolder or AttachNone
	Folder      string `json:"folder"`      // AttachFolder: the folder as the pages reach it (a share)
	Host        string `json:"host"`
	Version     string `json:"version"`
}

// Mailbox is the mailbox of the person in the register of the page.
type Mailbox struct {
	Exists      bool   `json:"exists"`
	Schema      string `json:"schema"`
	Number      int    `json:"number"`
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Attachments string `json:"attachments"` // where the pages find its attachments: AttachServer, AttachFolder or AttachNone
	Folder      string `json:"folder"`      // AttachFolder: the folder
	Policy      Policy `json:"policy"`
}

// Policy is how a client syncs: the settings of the page (sync and attachments), which a client does not choose.
type Policy struct {
	IntervalMinutes         int      `json:"interval_minutes"`
	PauseMS                 int      `json:"pause_ms"`
	BodyMaxChars            int      `json:"body_max_chars"`
	BatchSize               int      `json:"batch_size"`
	MirrorDeletions         bool     `json:"mirror_deletions"`
	MassDeletePercent       int      `json:"mass_delete_percent"`
	MassDeleteMin           int      `json:"mass_delete_min"`
	SkipDuplicates          bool     `json:"skip_duplicates"`
	Incremental             bool     `json:"incremental"`
	WatermarkOverlapMinutes int      `json:"watermark_overlap_minutes"`
	FullScanHours           int      `json:"full_scan_hours"`
	CheckFolderCounts       bool     `json:"check_folder_counts"`
	SkipTypes               []string `json:"skip_types"`
	MaxSizeMB               int      `json:"max_size_mb"`
	MinFreeMB               int      `json:"min_free_mb"`
	SliceMinutes            int      `json:"slice_minutes"`
	MaxUploadMB             int      `json:"max_upload_mb"`
}

// LeaseAnswer is the answer of the store operation lock.
type LeaseAnswer struct {
	Lease   string `json:"lease"`
	Seconds int    `json:"seconds"` // the lease ends this long after the last request that used it
}

// Space is the free space of the attachment folder of the page (GET space).
type Space struct {
	Free int64 `json:"free"`
}

// Error is the answer to a request that failed: a text in the language of the request, a code the client acts on, and
// for a mailbox that is not the one of the schema the two store keys.
type Error struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Bound string `json:"bound,omitempty"`
	Got   string `json:"got,omitempty"`
	// CodeMail: the mail server of the page, or its settings, are to blame and not the mails (Trouble), and the server
	// refused the login for good (Login); see hook.Relay
	Trouble bool `json:"trouble,omitempty"`
	Login   bool `json:"login,omitempty"`
}

// The codes of an Error, with the status they come with.
const (
	CodeUnauthorized = "unauthorized"     // 401: no token, or one that ended or was taken back: sign in again
	CodeNotAllowed   = "not_allowed"      // 403: the person may not sync a mailbox with the client (clients.allowed)
	CodeOff          = "clients_off"      // 404: the page accepts no clients
	CodeBadRequest   = "bad_request"      // 400
	CodeLocked       = "locked"           // 409: another sync holds the lock of the index (store.ErrLocked)
	CodeLease        = "lease"            // 409: the lease is not (any more) the one of the lock: take the lock again
	CodeMismatch     = "mailbox_mismatch" // 409: the schema belongs to another mailbox (store.ErrMailboxMismatch)
	CodeNotFound     = "not_found"        // 404: the message is gone (store.ErrNotFound)
	CodeNoMailbox    = "no_mailbox"       // 409: the mailbox was not set up (POST mailbox) yet
	CodeTooLarge     = "too_large"        // 413
	CodeNoSpace      = "no_space"         // 507: the disk of the attachment folder of the page is nearly full
	CodeNoServer     = "no_attachments"   // 409: the page keeps no attachments of clients
	CodeNoNotices    = "no_notices"       // 409: the page sends no notices of clients (clients.notices, smtp)
	CodeTooMany      = "too_many"         // 429: the notices of the last hour reached the limit, or the test mails did
	CodeMail         = "mail_failed"      // 502: the mail server of the page did not take the notice (Trouble, Login)
	CodeFailed       = "failed"           // 500
)

// StatusOf is the HTTP status of an error code.
func StatusOf(code string) int {
	switch code {
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeNotAllowed:
		return http.StatusForbidden
	case CodeOff, CodeNotFound:
		return http.StatusNotFound
	case CodeBadRequest:
		return http.StatusBadRequest
	case CodeLocked, CodeLease, CodeMismatch, CodeNoMailbox, CodeNoServer, CodeNoNotices:
		return http.StatusConflict
	case CodeTooMany:
		return http.StatusTooManyRequests
	case CodeMail:
		return http.StatusBadGateway
	case CodeTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeNoSpace:
		return http.StatusInsufficientStorage
	}
	return http.StatusInternalServerError
}

// The store operations: one for each method of store.Writer, and renew and unlock for the lease. The arguments and the
// answers are the types below and those of internal/model.
const (
	OpLock               = "lock"
	OpRenew              = "renew"
	OpUnlock             = "unlock"
	OpBindMailbox        = "bind_mailbox"
	OpKnown              = "known"
	OpFolderCounts       = "folder_counts"
	OpUpsert             = "upsert"
	OpUpdateMeta         = "update_meta"
	OpUpdateSenders      = "update_senders"
	OpMove               = "move"
	OpDelete             = "delete"
	OpRecordRun          = "record_run"
	OpScanStates         = "scan_states"
	OpSaveScanStates     = "save_scan_states"
	OpHeldElsewhere      = "held_elsewhere"
	OpHeldAsTwin         = "held_as_twin"
	OpPendingAttachments = "pending_attachments"
	OpSaveAttachments    = "save_attachments"
	OpPendingRecipients  = "pending_recipients"
	OpSaveRecipients     = "save_recipients"
	OpPendingContent     = "pending_content"
	OpSaveContent        = "save_content"
)

// The arguments of the store operations that take more than one value. The others take the value itself: upsert
// []model.Message, update_meta []model.MetaUpdate, update_senders []model.SenderUpdate, move []model.MoveUpdate, delete
// []int64, record_run model.RunRecord.
type (
	BindArgs struct {
		MailboxKey string `json:"mailbox_key"`
		Bind       bool   `json:"bind"`
	}
	StoreArgs struct {
		StoreKey string `json:"store_key"`
		Retry    bool   `json:"retry,omitempty"`
	}
	SaveScanStatesArgs struct {
		StoreKey string            `json:"store_key"`
		States   []model.ScanState `json:"states"`
		Forget   []string          `json:"forget"`
	}
	HeldElsewhereArgs struct {
		StoreKey string       `json:"store_key"`
		Items    []model.Meta `json:"items"`
	}
	HeldAsTwinArgs struct {
		StoreKey string       `json:"store_key"`
		Items    []model.Twin `json:"items"`
	}
	SaveAttachmentsArgs struct {
		MessageID int64                 `json:"message_id"`
		Rows      []model.AttachmentRow `json:"rows"`
	}
	SaveRecipientsArgs struct {
		MessageID int64                  `json:"message_id"`
		Update    model.RecipientsUpdate `json:"update"`
	}
	SaveContentArgs struct {
		MessageID int64               `json:"message_id"`
		Update    model.ContentUpdate `json:"update"`
	}
)

// The operations of the notice of unread mail (POST notice/{op}, 0.3.3). The client runs the hook of the notice
// (internal/hook) against the index on the page: it asks its Outlook whether a mail is still unread, and the page keeps
// what was decided. They come under a lease of their own, the lock of the notice of the index, which is not the lock of the
// sync (a notice does not wait for a sync). test and send are for a client that has the page send its notices: the page
// writes them itself, from the index, and sends them through its own mail server (smtp).
const (
	NoticeLock   = "lock"
	NoticeRenew  = "renew"
	NoticeUnlock = "unlock"
	NoticeDue    = "due"   // model.NoticeQuery -> []model.NoticeMail (store.Notices.UnreadDue)
	NoticeSave   = "save"  // NoticeSaveArgs (store.Notices.SaveNotices)
	NoticeCount  = "count" // NoticeCountArgs -> NoticeTally (store.Notices.NoticesSent)
	NoticeSend   = "send"  // NoticeSendArgs -> NoticeSent: the page writes and sends the notice
	NoticeTest   = "test"  // NoticeTestArgs: the page sends a test mail (no lease)
)

// MaxTestsPerHour is how many test mails the page sends for one client in an hour.
const MaxTestsPerHour = 5

type (
	NoticeSaveArgs struct {
		Outcome string  `json:"outcome"`
		IDs     []int64 `json:"ids"`
	}
	NoticeCountArgs struct {
		Since time.Time `json:"since"`
	}
	NoticeTally struct {
		Sent int `json:"sent"`
	}
	NoticeSendArgs struct {
		To           string  `json:"to"`
		IDs          []int64 `json:"ids"`
		AfterMinutes int     `json:"after_minutes"`
		BodyChars    int     `json:"body_chars"`
	}
	// NoticeSent says how many of the mails the notice listed, and how many were left out because they come from an
	// address of the notice itself (they are recorded as skipped).
	NoticeSent struct {
		Sent    int `json:"sent"`
		Skipped int `json:"skipped"`
	}
	NoticeTestArgs struct {
		To string `json:"to"`
	}
)
