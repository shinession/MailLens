// Command maillens copies the mail of the local Outlook into PostgreSQL and searches it there.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"maillens/internal/config"
	"maillens/internal/version"
)

const usage = `maillens %s - search your Outlook mail in PostgreSQL

Usage: maillens <command> [flags]

Commands:
  check      test the configuration, PostgreSQL, the sign-in of the web page and the connection to Outlook
             (check -update leaves Outlook out: the check that a new program passes before it takes over)
  migrate    create or update the tables in PostgreSQL
  sync       copy mail from Outlook into PostgreSQL once (the first run reads everything)
  serve      open the search page (http://127.0.0.1:8765/ unless configured otherwise; with auth.enabled behind
             a sign-in and a reverse proxy) and keep the index up to date from Outlook in the background until
             Ctrl+C (serve -no-sync only searches); with update.enabled it stays as the launcher of the page
             and moves it to a new release without closing the port
  run        the old name of serve
  gc         remove the attachment files that no message refers to any more
  dedupe     show the mail that is in the index twice (a mail backed up into a .pst, a mail that was delivered to
             its own sender: in Sent Items and in the folder it was delivered to); dedupe -apply removes the
             copies and keeps one message of each mail: the mailbox's, else the one that arrived first
  fixsenders give the mail that has a sender name but no sender address (the mail you sent yourself) the address of
             the owner of the mailbox; fixsenders -apply changes the messages
  hook       try the notice of unread mail: hook -test sends a test mail through the mail server of smtp, hook -dry-run
             checks the unread mail once and sends nothing (the notice itself runs inside serve when
             hooks.unread_notify.enabled is true)
  copyindex  copy the whole index from the database and schema of another settings file into the ones of this one
             (copyindex -from <source settings> [-config <target settings>]): only a report; -apply copies, into
             a new or empty schema, in one transaction; the attachment files stay where they are
  search     search from the command line
  status     show what the index holds and how the last sync went
  client     the window that signs in to a MailLens page and keeps the mailbox of this computer's Outlook in sync through it,
             without a config file or a database password (client -hidden: in the notification area); maillens.exe
             started without arguments and without config\maillens.json is the client (docs/client.md)
  version    print the version

Every command takes -config <file> (default: config\maillens.json next to the program).
Outlook can only be reached from a normal, non-administrator terminal: the one you start Outlook from.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		if clientMode() { // a double click on a maillens.exe without a config file: the client (docs/client.md)
			return cmdClient(nil, stdout, stderr)
		}
		fmt.Fprintf(stderr, usage, version.Version)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "maillens", version.Version)
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Fprintf(stdout, usage, version.Version)
		return 0
	case "check":
		return cmdCheck(rest, stdout, stderr)
	case "migrate":
		return cmdMigrate(rest, stdout, stderr)
	case "sync":
		return cmdSync(rest, stdout, stderr)
	case "serve":
		return cmdServe(rest, stdout, stderr)
	case "run":
		return cmdRun(rest, stdout, stderr)
	case "gc":
		return cmdGC(rest, stdout, stderr)
	case "dedupe":
		return cmdDedupe(rest, stdout, stderr)
	case "fixsenders":
		return cmdFixSenders(rest, stdout, stderr)
	case "hook":
		return cmdHook(rest, stdout, stderr)
	case "copyindex":
		return cmdCopyIndex(rest, stdout, stderr)
	case "search":
		return cmdSearch(rest, stdout, stderr)
	case "status":
		return cmdStatus(rest, stdout, stderr)
	case "client":
		return cmdClient(rest, stdout, stderr)
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n", cmd)
	fmt.Fprintf(stderr, usage, version.Version)
	return 2
}

// newFlags makes the flag set of a command with the -config flag that every command has.
func newFlags(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "", `config file (default: config\maillens.json next to the program)`)
	return fs, path
}

// parseFlags parses the arguments. ok is false when the command must stop with the given exit code.
func parseFlags(fs *flag.FlagSet, args []string) (code int, ok bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return 2, false
	}
	return 0, true
}

func loadConfig(path string) (*config.Config, error) {
	if path == "" {
		path = config.DefaultPath()
	}
	return config.Load(path)
}

// interruptContext ends on Ctrl+C or when the process is asked to stop.
func interruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// explainPG says what is wrong with a failed database connection, in the words people need.
func explainPG(err error, p config.Postgres) string {
	target := fmt.Sprintf("%s:%d database %q as user %q", p.Host, p.Port, p.Database, p.User)
	var pe *pgconn.PgError
	msg := err.Error()
	switch {
	case errors.As(err, &pe) && pe.Code == "28P01":
		return target + ": the password is wrong or missing. Set postgres.password in the config file, or the environment variable MAILLENS_PG_PASSWORD"
	case errors.As(err, &pe) && pe.Code == "28000":
		return fmt.Sprintf("%s: the server refused this user or host (check pg_hba.conf): %s", target, pe.Message)
	case errors.As(err, &pe) && pe.Code == "3D000":
		return target + ": the database does not exist. Create it first, see the README"
	case strings.Contains(msg, "actively refused") || strings.Contains(msg, "connection refused"):
		return target + ": PostgreSQL is not reachable. Is the service running, and is the port right?"
	}
	return fmt.Sprintf("%s: %v", target, err)
}

// commas writes a number with thousands separators.
func commas(n int64) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func humanBytes(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%d B", n)
	case n < k*k:
		return fmt.Sprintf("%.0f KB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/(k*k))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(k*k*k))
}

func localTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}
