package selfupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// A launcher and a service it runs talk over the standard input and output of the service: the launcher writes
// commands, one word on a line, and the service writes events, one JSON object on a line. The log of the service goes
// to its standard error, which is the console of the launcher. When the launcher ends, however that happens, the
// standard input of the service ends, and the service stops.
const (
	// EnvLauncher is set for a service that a launcher started; its value is the process id of the launcher.
	EnvLauncher = "MAILLENS_LAUNCHER"
	// EnvTakeOver is set for a service that takes the port over from a running one.
	EnvTakeOver = "MAILLENS_TAKE_OVER"

	// CommandRetire: stop listening, finish the requests that are running, and end.
	CommandRetire = "retire"
	// CommandStay: the new program was refused; go on, and look for releases again.
	CommandStay = "stay"
	// CommandConfirmed: a service that took the port over is accepted: it starts its work in the background (the sync,
	// the notice of unread mail) and looks for releases.
	CommandConfirmed = "confirmed"

	eventWaiting   = "waiting"   // ready to serve, the port is wanted
	eventListening = "listening" // listening
	eventReplace   = "replace"   // a new program is in place and is to be started
	eventExit      = "exit"      // not written by a service: the launcher notes that it ended
)

// event is what a service tells its launcher.
type event struct {
	Event    string `json:"event"`
	Address  string `json:"address,omitempty"`
	Version  string `json:"version,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Previous string `json:"previous,omitempty"`

	code int // of eventExit
}

// Link is the connection of a service to the launcher that started it.
type Link struct {
	takeOver bool
	commands chan string
	gone     chan struct{}

	mu  sync.Mutex
	out io.Writer
}

// Attach returns the link to the launcher that started this process, nil when none did.
func Attach() *Link {
	if os.Getenv(EnvLauncher) == "" {
		return nil
	}
	return NewLink(os.Stdin, os.Stdout, os.Getenv(EnvTakeOver) != "")
}

// NewLink is a link that reads the commands of a launcher from in and writes the events of the service to out. Attach
// makes the one of a service that a launcher started; tests make others.
func NewLink(in io.Reader, out io.Writer, takeOver bool) *Link {
	l := &Link{takeOver: takeOver, commands: make(chan string, 16), gone: make(chan struct{}), out: out}
	go func() {
		defer close(l.commands)
		defer close(l.gone)
		lines := bufio.NewScanner(in)
		for lines.Scan() {
			if command := strings.TrimSpace(lines.Text()); command != "" {
				l.commands <- command
			}
		}
	}()
	return l
}

// TakeOver reports whether this service is to take the port over from a running one.
func (l *Link) TakeOver() bool { return l.takeOver }

// Commands are the commands of the launcher; the channel is closed when there will be no more.
func (l *Link) Commands() <-chan string { return l.commands }

// Gone is closed when the launcher has ended, or wants this service to stop.
func (l *Link) Gone() <-chan struct{} { return l.gone }

// Waiting says that the service is ready to serve and wants the port.
func (l *Link) Waiting() { l.send(event{Event: eventWaiting}) }

// Listening says that the service listens on address.
func (l *Link) Listening(address string) { l.send(event{Event: eventListening, Address: address}) }

// Replace asks the launcher to start the program that was put in place.
func (l *Link) Replace(i Installed) {
	l.send(event{Event: eventReplace, Version: i.To, SHA256: i.SHA256, Previous: i.Previous})
}

func (l *Link) send(e event) {
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.out.Write(append(line, '\n')) // a launcher that is gone shows on Gone
}

// How often Listen tries a port that is still held: often while the handover is due, for the time in which nobody
// listens is as long as the pause; less often when it takes long.
const (
	takeOverPoll     = time.Millisecond
	takeOverEager    = 5 * time.Second
	takeOverSlowPoll = 20 * time.Millisecond
)

// Listen listens on address. While another process still listens there it tries again, until wait has passed or ctx
// ends. Windows lets the port be taken as soon as the other process has closed its listener, while that process goes
// on serving the connections it has accepted.
func Listen(ctx context.Context, network, address string, wait time.Duration) (net.Listener, error) {
	began := time.Now()
	for {
		listener, err := net.Listen(network, address)
		if err == nil || time.Since(began) > wait {
			return listener, err
		}
		pause := takeOverPoll
		if time.Since(began) > takeOverEager {
			pause = takeOverSlowPoll
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
}
