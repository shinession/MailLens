package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"maillens/internal/attach"
	"maillens/internal/config"
	"maillens/internal/model"
	"maillens/internal/store/pg"
	"maillens/internal/version"
	"maillens/internal/web"
)

// registration is what this maillens says about the mailbox of its index in the register of its database.
func registration(ctx context.Context, cfg *config.Config, db *pg.DB) pg.Registration {
	name := cfg.Mailbox.Name
	if name == "" {
		if key, err := db.BoundMailbox(ctx); err == nil {
			name = strings.TrimSpace(strings.TrimPrefix(key, "mailbox:"))
		}
	}
	if name == "" {
		name = cfg.Postgres.Schema
	}
	dir := cfg.Mailbox.AttachmentsPath
	if dir == "" {
		dir = cfg.Attachments.Dir
	}
	host, _ := os.Hostname()
	return pg.Registration{
		Name: name, OwnerEmail: strings.TrimSpace(cfg.Auth.OwnerEmail), Mode: cfg.Mailbox.Mode,
		AttachmentsDir: dir, Host: host, Version: version.Version,
	}
}

// register puts the mailbox of this index into the register of its database. A failure is logged and is no reason to stop:
// the page then shows the mailbox of this process alone, as before there was a register.
func register(ctx context.Context, cfg *config.Config, db *pg.DB, log *slog.Logger) (model.Mailbox, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	box, err := db.Register(ctx, registration(ctx, cfg, db))
	if err != nil {
		log.Error("the mailbox cannot be put into the register of the database: the page shows this mailbox only", "schema", cfg.Postgres.Schema, "error", err)
		return model.Mailbox{}, false
	}
	return box, true
}

// mailboxFiles gives a page of the register the attachment folder of each mailbox: the folder of this process for its own
// mailbox, and for the others the folder that the register names, when this computer can reach it. Nothing is created.
type mailboxFiles struct {
	home    int
	homeDir *attach.Dir // nil when this process has no attachment folder
	boxes   interface {
		Mailboxes(ctx context.Context) ([]model.Mailbox, error)
	}
	log *slog.Logger

	mu     sync.Mutex
	opened map[string]*attach.Dir // by path; nil when it could not be opened
	at     map[string]time.Time   // when a path that could not be opened was tried
}

func (f *mailboxFiles) of(number int) web.AttachmentOpener {
	if number == f.home {
		if f.homeDir == nil {
			return nil
		}
		return f.homeDir
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	boxes, err := f.boxes.Mailboxes(ctx)
	if err != nil {
		return nil
	}
	path := ""
	for _, b := range boxes {
		if b.Number == number {
			path = strings.TrimSpace(b.AttachmentsDir)
		}
	}
	if path == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.opened[path]; ok && (d != nil || time.Since(f.at[path]) < time.Minute) {
		if d == nil {
			return nil
		}
		return d
	}
	d, err := attach.OpenExisting(path)
	if err != nil {
		f.log.Warn("the attachment folder of a mailbox of the register cannot be used: its attachments are not handed out here", "number", number, "error", err)
		d = nil
	}
	f.opened[path], f.at[path] = d, time.Now()
	if d == nil {
		return nil
	}
	return d
}
