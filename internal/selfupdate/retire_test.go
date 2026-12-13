package selfupdate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// oldServer is a server that is about to be replaced; /slow answers when release is closed.
func oldServer(t *testing.T) (srv *http.Server, drain *Drain, listener net.Listener, served chan error, release chan struct{}) {
	t.Helper()
	release = make(chan struct{})
	srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = io.WriteString(w, "old")
	})}
	drain = Follow(srv)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served = make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return
}

type caller struct {
	conn net.Conn
	in   *bufio.Reader
}

func dial(t *testing.T, address string) caller {
	t.Helper()
	conn, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	return caller{conn, bufio.NewReader(conn)}
}

func (c caller) send(t *testing.T, path string) {
	t.Helper()
	if _, err := fmt.Fprintf(c.conn, "GET %s HTTP/1.1\r\nHost: test\r\n\r\n", path); err != nil {
		t.Fatalf("send %s: %v", path, err)
	}
}

func (c caller) answer(t *testing.T) (body string, last bool) {
	t.Helper()
	resp, err := http.ReadResponse(c.in, nil)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	return string(data), resp.Close
}

func waitForConnections(t *testing.T, d *Drain, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); d.connections() != n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections, want %d", d.connections(), n)
		}
	}
}

func TestAServerThatGivesUpItsPortAnswersOnEveryConnectionItAccepted(t *testing.T) {
	srv, drain, listener, served, release := oldServer(t)
	address := listener.Addr().String()
	early := dial(t, address) // accepted, its request not sent yet
	slow := dial(t, address)  // its request is running
	slow.send(t, "/slow")
	kept := dial(t, address) // has been used and is kept alive
	kept.send(t, "/")
	if _, last := kept.answer(t); last {
		t.Fatal("a connection is kept alive before")
	}
	waitForConnections(t, drain, 3)

	retired := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go func() { retired <- drain.Retire(ctx, srv, listener, served) }()
	next, err := Listen(context.Background(), "tcp4", address, 5*time.Second)
	if err != nil {
		t.Fatalf("the port is free for the new program: %v", err)
	}
	defer next.Close()

	for name, c := range map[string]caller{"the connection without a request yet": early, "the kept alive one": kept} {
		c.send(t, "/")
		if body, last := c.answer(t); body != "old" || !last {
			t.Errorf("%s: %q, closed after it: %v", name, body, last)
		}
	}
	select {
	case err := <-retired:
		t.Fatalf("done while a request is running: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if body, _ := slow.answer(t); body != "old" {
		t.Errorf("the running request: %q", body)
	}
	_ = slow.conn.Close()
	select {
	case err := <-retired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not done although every connection is")
	}
}

func TestWhatIsStillOpenAfterTheLimitIsCut(t *testing.T) {
	srv, drain, listener, served, _ := oldServer(t)
	slow := dial(t, listener.Addr().String())
	slow.send(t, "/slow")
	waitForConnections(t, drain, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := drain.Retire(ctx, srv, listener, served); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	if _, err := slow.in.ReadByte(); err == nil {
		t.Fatal("the connection is closed")
	}
}
