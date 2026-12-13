package selfupdate

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestAServiceAndItsLauncherTalkInLines(t *testing.T) {
	var said bytes.Buffer
	link := NewLink(strings.NewReader("retire\n\n confirmed \n"), &said, true)
	var commands []string
	for c := range link.Commands() {
		commands = append(commands, c)
	}
	if strings.Join(commands, ",") != "retire,confirmed" || !link.TakeOver() {
		t.Fatalf("commands %q, take over %v", commands, link.TakeOver())
	}
	select {
	case <-link.Gone():
	case <-time.After(time.Second):
		t.Fatal("the end of the commands must show")
	}
	link.Waiting()
	link.Listening("0.0.0.0:8100")
	link.Replace(Installed{From: "1", To: "2", SHA256: "ab", Previous: `C:\api\maillens.old-1.exe`})
	want := `{"event":"waiting"}
{"event":"listening","address":"0.0.0.0:8100"}
{"event":"replace","version":"2","sha256":"ab","previous":"C:\\api\\maillens.old-1.exe"}
`
	if said.String() != want {
		t.Fatalf("events:\n%s", said.String())
	}
}

func TestOnlyAServiceThatALauncherStartedHasALink(t *testing.T) {
	t.Setenv(EnvLauncher, "")
	if Attach() != nil {
		t.Fatal("no launcher, no link")
	}
	env := serviceEnvironment([]string{"A=1", strings.ToLower(EnvTakeOver) + "=1", EnvLauncher + "=old"}, false)
	if len(env) != 2 || env[0] != "A=1" || !strings.HasPrefix(env[1], EnvLauncher+"=") || env[1] == EnvLauncher+"=old" {
		t.Fatalf("environment: %q", env)
	}
	if env = serviceEnvironment(nil, true); len(env) != 2 || env[1] != EnvTakeOver+"=1" {
		t.Fatalf("environment of a take over: %q", env)
	}
}

func TestThePortIsTakenAsSoonAsItIsGivenUp(t *testing.T) {
	first, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := first.Addr().String()
	if _, err := Listen(context.Background(), "tcp4", address, 50*time.Millisecond); err == nil {
		t.Fatal("the port is held")
	}
	// a connection that was accepted before goes on while another listener takes the port
	client, err := net.Dial("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	accepted, err := first.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = first.Close()
	}()
	second, err := Listen(context.Background(), "tcp4", address, 10*time.Second)
	if err != nil {
		t.Fatalf("after the first listener closed: %v", err)
	}
	defer second.Close()
	if _, err := client.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := accepted.Read(make([]byte, 1)); err != nil {
		t.Fatalf("the accepted connection: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Listen(ctx, "tcp4", address, time.Minute); err == nil {
		t.Fatal("a stop ends the wait")
	}
}
