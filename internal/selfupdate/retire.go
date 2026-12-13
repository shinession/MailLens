package selfupdate

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Drain follows the connections of a server, so that the server can give up its port and still answer on every
// connection it has accepted. http.Server.Shutdown does not do that: a request that it reads after it was called is
// dropped without an answer, which a switch to a new program would do to whoever connected just before it.
type Drain struct {
	retiring atomic.Bool

	mu   sync.Mutex
	open map[net.Conn]struct{}
}

// retirePoll is the time between two looks at whether the last connection is done.
const retirePoll = 50 * time.Millisecond

// Follow follows the connections of srv. Call it before srv serves, with its handler set.
func Follow(srv *http.Server) *Drain {
	d := &Drain{open: map[net.Conn]struct{}{}}
	next := srv.Handler
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d.retiring.Load() {
			w.Header().Set("Connection", "close") // the next request of this caller goes to the new program
		}
		next.ServeHTTP(w, r)
	})
	srv.ConnState = func(c net.Conn, state http.ConnState) {
		d.mu.Lock()
		defer d.mu.Unlock()
		switch state {
		case http.StateNew:
			d.open[c] = struct{}{}
		case http.StateClosed, http.StateHijacked:
			delete(d.open, c)
		}
	}
	return d
}

func (d *Drain) connections() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.open)
}

// Retire closes the listener and waits until srv is done with every connection it has accepted. served gets the end of
// srv.Serve(listener). Nothing is cut off while ctx lasts: a request that is running finishes, a connection that has
// not sent its request yet is answered, and one that is kept alive closes after its next request or when it has been
// idle for the idle timeout of srv. What is still open when ctx ends is closed.
func (d *Drain) Retire(ctx context.Context, srv *http.Server, listener net.Listener, served <-chan error) error {
	d.retiring.Store(true)
	_ = listener.Close()
	select {
	case <-served: // Serve has taken note of every connection it accepted
	case <-ctx.Done():
	}
	poll := time.NewTicker(retirePoll)
	defer poll.Stop()
	for d.connections() > 0 {
		select {
		case <-ctx.Done():
			n := d.connections()
			_ = srv.Close()
			return fmt.Errorf("%d connection(s) were still open: %w", n, ctx.Err())
		case <-poll.C:
		}
	}
	return nil
}
