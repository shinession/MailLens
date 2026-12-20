package hook

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"maillens/internal/model"
)

// fakeRelay is the page of a client that sends the notice itself (0.3.3).
type fakeRelay struct {
	calls []relayCall
	err   error // every call fails with it while it is set
	left  int   // how many of the mails it leaves out of every notice
}

type relayCall struct {
	to    string
	ids   []int64
	after time.Duration
	chars int
}

func (f *fakeRelay) SendNotice(_ context.Context, to string, ids []int64, after time.Duration, excerptChars int) (int, error) {
	f.calls = append(f.calls, relayCall{to, slices.Clone(ids), after, excerptChars})
	if f.err != nil {
		return 0, f.err
	}
	return len(ids) - f.left, nil
}

// relayErr is an error of a relay that says what it means for the mails, as the errors of the client's page do.
type relayErr struct{ trouble, login bool }

func (e relayErr) Error() string       { return "the page did not send the notice" }
func (e relayErr) ServerTrouble() bool { return e.trouble }
func (e relayErr) LoginRefused() bool  { return e.login }

func relayRig(t *testing.T) (*rig, *fakeRelay) {
	r := newRig(t)
	rel := &fakeRelay{}
	r.n.Relay = rel
	return r, rel
}

func TestARelayIsGivenTheMailsByNumberAndTheTextIsNotRead(t *testing.T) {
	r, rel := relayRig(t)
	m1, m2 := r.add(min(20)), r.add(min(15))
	res, err := r.tick()
	if err != nil || res.Sent != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(r.mail.sent) != 0 || r.mail.calls != 0 {
		t.Errorf("the mailer was used: %d", r.mail.calls)
	}
	want := relayCall{noticeTo, []int64{m1.m.ID, m2.m.ID}, 10 * time.Minute, 300}
	if len(rel.calls) != 1 || rel.calls[0].to != want.to || !slices.Equal(rel.calls[0].ids, want.ids) || rel.calls[0].after != want.after || rel.calls[0].chars != want.chars {
		t.Fatalf("relay calls %+v, want %+v", rel.calls, want)
	}
	for _, q := range r.st.queries {
		if q.BodyChars != 0 {
			t.Errorf("the text of the mail was read for a relay: %+v", q)
		}
	}
	if r.st.decided[m1.m.ID] != model.NoticeSent || r.st.decided[m2.m.ID] != model.NoticeSent {
		t.Errorf("decided %v", r.st.decided)
	}
	// told about once
	r.advance(time.Minute)
	if _, err := r.tick(); err != nil || len(rel.calls) != 1 {
		t.Errorf("%d calls %v", len(rel.calls), err)
	}
}

// Until 0.3.3 a mail that the page left out counted as told about: the log of the client said so about mail that nobody had
// heard of.
func TestWhatTheRelayLeftOutIsNotCountedAsToldAbout(t *testing.T) {
	r, rel := relayRig(t)
	m1, m2, m3 := r.add(min(20)), r.add(min(15)), r.add(min(12))
	rel.left = 1
	res, err := r.tick()
	if err != nil || res.Sent != 2 || res.Skipped != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, m := range []*fakeMsg{m1, m2, m3} {
		if o, done := r.st.decided[m.m.ID]; done {
			t.Errorf("message %d was recorded as %s: the relay has recorded what it did, the hook does not know which one was left out", m.m.ID, o)
		}
	}
	rel.left = 3
	if res, err = r.tick(); err != nil || res.Sent != 0 || res.Skipped != 3 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestWithoutARelayTheTextIsReadForTheNotice(t *testing.T) {
	r := newRig(t)
	r.add(min(20))
	if _, err := r.tick(); err != nil {
		t.Fatal(err)
	}
	if len(r.st.queries) == 0 || r.st.queries[0].BodyChars != ReadChars(300) || ReadChars(300) != 300*excerptReadFactor {
		t.Errorf("queries %+v", r.st.queries)
	}
	if ReadChars(-5) != 0 {
		t.Errorf("ReadChars(-5) = %d", ReadChars(-5))
	}
}

func TestARelayThatBlamesItsServerUsesUpNoTries(t *testing.T) {
	r, rel := relayRig(t)
	m := r.add(min(15))
	rel.err = relayErr{trouble: true}
	for range MaxAttempts + 2 {
		res, err := r.tick()
		if err == nil || res.Retry != 1 || res.Failed != 0 {
			t.Fatalf("%+v %v", res, err)
		}
		r.advance(time.Minute)
	}
	if _, done := r.st.decided[m.m.ID]; done {
		t.Fatalf("the mail was given up: %v", r.st.decided)
	}
	rel.err = nil
	if res, err := r.tick(); err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestARelayErrorThatIsNotTheServersCountsAsTheMailsOwn(t *testing.T) {
	r, rel := relayRig(t)
	m := r.add(min(15))
	rel.err = errors.New("something else")
	for i := range MaxAttempts {
		res, err := r.tick()
		if err == nil {
			t.Fatalf("check %d: no error", i)
		}
		if i == MaxAttempts-1 && res.Failed != 1 {
			t.Fatalf("%+v", res)
		}
		r.advance(time.Minute)
	}
	if r.st.decided[m.m.ID] != model.NoticeFailed {
		t.Fatalf("decided %v", r.st.decided)
	}
}

func TestARelayWhoseServerRefusedTheLoginIsLeftAlone(t *testing.T) {
	r, rel := relayRig(t)
	r.add(min(15))
	rel.err = relayErr{trouble: true, login: true}
	if _, err := r.tick(); err == nil {
		t.Fatal("no error")
	}
	rel.err = nil
	r.advance(time.Minute)
	if res, err := r.tick(); err != nil || res.Retry != 1 || len(rel.calls) != 1 {
		t.Fatalf("%+v %v, %d calls", res, err, len(rel.calls))
	}
	r.advance(LoginRetryEvery)
	if res, err := r.tick(); err != nil || res.Sent != 1 || len(rel.calls) != 2 {
		t.Fatalf("%+v %v, %d calls", res, err, len(rel.calls))
	}
}

func TestRunTellsTheOutcomeOfEveryCheck(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan Result, 1)
	r.n.Checked = func(res Result, err error) {
		if err != nil {
			t.Errorf("check: %v", err)
		}
		got <- res
		cancel()
	}
	done := make(chan struct{})
	go func() { defer close(done); r.n.Run(ctx) }()
	select {
	case res := <-got:
		if res.Sent != 1 {
			t.Errorf("%+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no check was told")
	}
	<-done
}
