package selfupdate

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeProgram makes the test program act as a released program, in the way its value says.
const fakeProgram = "SELFUPDATE_TEST_PROGRAM"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeProgram); mode != "" {
		os.Exit(act(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func act(mode string, args []string) int {
	version := slices.Contains(args, "-version")
	check := len(args) > 1 && args[0] == "check" && args[1] == "-update"
	switch {
	case mode == "hold": // a program that runs until its input is closed
		fmt.Println("running")
		_, _ = io.Copy(io.Discard, os.Stdin)
	case os.Getenv(EnvLauncher) != "" && !version:
		fmt.Println("the variables of the launcher reached the checked program")
		return 4
	case mode == "slow":
		time.Sleep(10 * time.Second)
	case mode == "good" && version:
		fmt.Println("maillens v9.9.9")
	case mode == "good" && check && slices.Equal(args[2:], []string{"-config", `C:\maillens\config\maillens.json`}):
		fmt.Println("maillens 9.9.9\nconfiguration: ok     C:\\maillens\\config\\maillens.json\npostgresql   : ok     127.0.0.1:5432")
	case mode == "broken" && version:
		fmt.Println("dash_go 1.0.0")
	case mode == "broken" && check:
		fmt.Println("maillens 9.9.9\nconfiguration: ok     c.json\npostgresql   : FAILED connection refused\nsign-in      : ok     ready\n" +
			"accounts     : FAILED no answer")
		return 1
	case mode == "wrong settings" && check:
		fmt.Println("maillens 9.9.9\nconfiguration: FAILED config c.json: postgres.port 0 is out of range")
		return 1
	case mode == "refused" && check:
		fmt.Fprintln(os.Stderr, "maillens: unknown command \"check\"")
		return 2
	default:
		return 3
	}
	return 0
}

func program(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestTheCheckerAsksTheProgram(t *testing.T) {
	checker := ExecChecker{ConfigPath: `C:\maillens\config\maillens.json`}
	t.Setenv(fakeProgram, "good")
	t.Setenv(EnvLauncher, "123") // the watcher runs in a service that a launcher started
	if v, err := checker.Version(context.Background(), program(t)); err != nil || v != "9.9.9" {
		t.Fatalf("version %q %v", v, err)
	}
	if err := checker.Config(context.Background(), program(t)); err != nil {
		t.Fatalf("check with the configuration file of the service, without the variables of the launcher: %v", err)
	}
}

func TestTheCheckerSaysWhatIsWrong(t *testing.T) {
	for mode, want := range map[string]string{
		"broken":         "postgresql   : FAILED connection refused; accounts     : FAILED no answer",
		"wrong settings": "configuration: FAILED config c.json: postgres.port 0 is out of range",
		"refused":        `maillens: unknown command "check"`,
	} {
		t.Setenv(fakeProgram, mode)
		if err := (ExecChecker{}).Config(context.Background(), program(t)); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	t.Setenv(fakeProgram, "broken")
	if _, err := (ExecChecker{}).Version(context.Background(), program(t)); err == nil || !strings.Contains(err.Error(), "dash_go 1.0.0") {
		t.Errorf("a program of another service: %v", err)
	}
	t.Setenv(fakeProgram, "slow")
	if err := (ExecChecker{Timeout: 300 * time.Millisecond}).Config(context.Background(), program(t)); err == nil || !strings.Contains(err.Error(), "did not answer within") {
		t.Errorf("a program that hangs: %v", err)
	}
}
