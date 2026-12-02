package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"maillens/internal/engine"
	"maillens/internal/store"
)

func TestSuggestSchemaMakesALegalName(t *testing.T) {
	cases := map[string]string{
		"mailbox:jane.doe@example.com":        "mb_jane_doe_example_com",
		"mailbox:Jane Doe (Sales)":            "mb_jane_doe_sales",
		"mailbox:--odd--@@name--":             "mb_odd_name",
		"mailbox:":                            "mb",
		"mailbox:" + strings.Repeat("x", 100): "mb_" + strings.Repeat("x", 60),
	}
	for in, want := range cases {
		got := suggestSchema(in)
		if got != want {
			t.Errorf("suggestSchema(%q) = %q, want %q", in, got, want)
		}
		if len(got) > 63 {
			t.Errorf("%q is longer than a schema name may be", got)
		}
	}
}

func TestExplainMismatchNamesTheSchemaToUse(t *testing.T) {
	err := fmt.Errorf("run: %w", &store.MailboxMismatch{Bound: "mailbox:me@example.com", Got: "mailbox:you@example.com"})
	var out bytes.Buffer
	explainMismatch(&out, err)
	if !strings.Contains(out.String(), "mb_you_example_com") || !strings.Contains(out.String(), "postgres.schema") {
		t.Errorf("%s", out.String())
	}
	out.Reset()
	explainMismatch(&out, errors.New("something else"))
	if out.Len() != 0 {
		t.Error("only a mismatch is explained")
	}
}

func TestPrintResultSaysWhatHappenedAndHowTheFoldersWereScanned(t *testing.T) {
	var out bytes.Buffer
	r := engine.Result{Added: 3, Updated: 1, Unchanged: 1200, Duration: 2 * time.Second, FullFolders: 1, ChangeFolders: 7}
	r.Attachments = engine.AttachResult{Messages: 2, Saved: 4, Known: 1, Skipped: 1, Bytes: 5 << 20}
	printResult(&out, r, false)
	got := out.String()
	for _, want := range []string{"added 3", "unchanged 1,200", "1 scanned completely, 7 for changes only", "4 new file(s) (5.0 MB)", "1 already stored", "1 skipped"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from:\n%s", want, got)
		}
	}

	out.Reset()
	printResult(&out, engine.Result{Added: 1}, true)
	if !strings.Contains(out.String(), "dry run") || strings.Contains(out.String(), "attachments:") || strings.Contains(out.String(), "folders:") {
		t.Errorf("a run without attachments and folders says nothing about them: %s", out.String())
	}
}

func TestOneLineKeepsAnErrorOnALine(t *testing.T) {
	if got := oneLine("a\n  b\t c", 50); got != "a b c" {
		t.Errorf("%q", got)
	}
	if got := oneLine(strings.Repeat("x", 30), 10); got != strings.Repeat("x", 10)+"..." {
		t.Errorf("%q", got)
	}
}

func TestPrintResultSaysWhatBecameOfTheRecipients(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, engine.Result{Recipients: engine.RecipientsResult{Messages: 5, Failed: 1, Gone: 2}}, false)
	if got := out.String(); !strings.Contains(got, "recipients: 5 message(s) read, 1 failed, 2 vanished") || strings.Contains(got, "stopped early") {
		t.Errorf("%s", got)
	}
	out.Reset()
	printResult(&out, engine.Result{Recipients: engine.RecipientsResult{Failed: 10, Abandoned: 400}}, false)
	if got := out.String(); !strings.Contains(got, "stopped early with 400 message(s) left") {
		t.Errorf("a pass that gave up says so: %s", got)
	}
	out.Reset()
	printResult(&out, engine.Result{Added: 1}, false)
	if strings.Contains(out.String(), "recipients:") {
		t.Errorf("a run that read no recipients says nothing about them: %s", out.String())
	}
}
