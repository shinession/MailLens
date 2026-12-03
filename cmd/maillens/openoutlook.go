package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"maillens/internal/config"
	"maillens/internal/source/outlook"
	"maillens/internal/web"
)

// outlookOpener is what the "Open in Outlook" button of the page calls: it opens one message in a window of the Outlook that
// runs on this computer. It makes a connection of its own for the click (the one of the background sync is only held while
// a run needs it) and never starts Outlook: a window of an Outlook that nobody started is not what the person wants.
func outlookOpener(cfg *config.Config, log *slog.Logger) func(ctx context.Context, storeKey, entryID string) error {
	var mu sync.Mutex // one window at a time: two clicks are two requests, and Outlook is asked one after the other
	return func(ctx context.Context, storeKey, entryID string) error {
		mu.Lock()
		defer mu.Unlock()
		// Outlook's own calls cannot be interrupted, so a connection that hangs is left behind when the request gives up; it
		// shows nothing when it comes back, because Show looks at the context first.
		type result struct{ err error }
		done := make(chan result, 1)
		go func() {
			src, err := outlook.Open(outlook.Options{Stores: cfg.Outlook.Stores, ExcludeFolders: cfg.Outlook.ExcludeFolders}, log)
			if err != nil {
				if errors.Is(err, outlook.ErrUnavailable) {
					err = fmt.Errorf("%w: %v", web.ErrOutlookUnavailable, err)
				}
				done <- result{err}
				return
			}
			defer src.Close()
			if _, err := src.Stores(ctx); err != nil {
				done <- result{err}
				return
			}
			done <- result{src.Show(ctx, storeKey, entryID)}
		}()
		select {
		case r := <-done:
			return r.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
