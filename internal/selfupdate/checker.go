package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ExecChecker asks a copied program what it is and whether it can work here, by running it. A program is only run
// after its manifest was found signed and its sha256 right.
type ExecChecker struct {
	ConfigPath string        // the configuration file of the running service; the new program is checked with it
	Timeout    time.Duration // of each run, one minute when zero
}

// Version runs "program -version", which prints "maillens <version>".
func (c ExecChecker) Version(ctx context.Context, program string) (string, error) {
	out, err := c.run(ctx, program, "-version")
	if err != nil {
		return "", fmt.Errorf("run the new program: %w", err)
	}
	line := firstLine(out)
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != Name {
		return "", fmt.Errorf("the new program does not say what version it is (it printed %q)", line)
	}
	return NormalizeVersion(fields[1]), nil
}

// Config runs "program check -update -config <file>": the check of the configuration, the database, the sign-in and the
// attachment folder, without Outlook. It opens no port and changes nothing.
func (c ExecChecker) Config(ctx context.Context, program string) error {
	args := []string{"check", "-update"}
	if c.ConfigPath != "" {
		args = append(args, "-config", c.ConfigPath)
	}
	out, err := c.run(ctx, program, args...)
	if err == nil {
		return nil
	}
	reason := failures(out)
	if reason == "" || errors.Is(err, context.DeadlineExceeded) {
		reason = err.Error()
	}
	return fmt.Errorf("the new program does not pass its check: %s", reason)
}

func (c ExecChecker) run(ctx context.Context, program string, args ...string) (string, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = time.Minute // the first run of a new file can be slow while a virus scanner looks at it
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = withoutLauncher(os.Environ())
	cmd.WaitDelay = 2 * time.Second
	out := &capped{max: 16 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("it did not answer within %s: %w", timeout, context.DeadlineExceeded)
	}
	return out.buf.String(), err
}

// capped keeps the first bytes of what a program prints and drops the rest.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return clip(line)
		}
	}
	return ""
}

// failures are the lines of the output of the check that say what is wrong: its FAILED rows ("label : FAILED text")
// and an error that ended it ("maillens: ...").
func failures(s string) string {
	var found []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if _, rest, ok := strings.Cut(line, ":"); ok && strings.HasPrefix(strings.TrimSpace(rest), "FAILED") || strings.HasPrefix(line, Name+":") {
			found = append(found, line)
		}
	}
	return clip(strings.Join(found, "; "))
}

func clip(line string) string {
	if len(line) > 400 {
		return line[:400] + "..."
	}
	return line
}
