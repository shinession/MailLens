package main

import (
	"bytes"
	"strings"
	"testing"

	"maillens/internal/config"
	"maillens/internal/engine"
	"maillens/internal/model"
)

func TestPrintResultSaysHowManyCopiesWereNotIndexed(t *testing.T) {
	var out bytes.Buffer
	printResult(&out, engine.Result{Added: 2, Duplicates: 1674}, false)
	if got := out.String(); !strings.Contains(got, "copies not indexed 1,674") {
		t.Errorf("%s", got)
	}
	out.Reset()
	printResult(&out, engine.Result{Added: 2}, false)
	if strings.Contains(out.String(), "copies") {
		t.Errorf("a run without copies says nothing about them: %s", out.String())
	}
}

func TestTheDuplicatesReportSaysWhatGoesWhatStaysAndWhatToDo(t *testing.T) {
	cfg := config.Default()
	rep := model.DuplicateReport{
		Messages: 48756, Untouched: 4840, Remove: 1674, RemoveBy: map[string]int64{`pst:b`: 4, `pst:a`: 1660, `mailbox:x`: 10}, RemoveSame: 7,
		HeldBack: 2, NearMisses: 12, Lookalikes: 31,
	}
	var out bytes.Buffer
	printDuplicates(&out, rep, false, &cfg)
	got := out.String()
	for _, want := range []string{"48,756  messages in the index", "4,840  have no Message-ID", "1,674  copies of a mail that another message holds",
		"1,660    in pst:a", "4    in pst:b", "10    in mailbox:x", "7  of them are in the store of the message that keeps the mail: it was delivered twice",
		"12  mails share the Message-ID", "31  have no Message-ID but the sender", "2  more copies stay for now",
		"the one that arrived first", "nothing was changed", "maillens dedupe -apply", "back up the database"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from:\n%s", want, got)
		}
	}
	if strings.Index(got, "in mailbox:x") > strings.Index(got, "in pst:a") || strings.Index(got, "in pst:a") > strings.Index(got, "in pst:b") {
		t.Errorf("the stores are listed in order:\n%s", got)
	}
	if strings.Contains(got, "left alone (a mail may be filed twice") || strings.Contains(got, "repeats") {
		t.Errorf("the same mail twice in one store is not left alone any more:\n%s", got)
	}
	if strings.Contains(got, "WARNING") {
		t.Errorf("no warning while copies are skipped:\n%s", got)
	}

	out.Reset()
	rep.Removed = 1674
	printDuplicates(&out, rep, true, &cfg)
	if got := out.String(); !strings.Contains(got, "removed 1,674 copies; the index holds 47,082 messages") || strings.Contains(got, "nothing was changed") {
		t.Errorf("%s", got)
	}

	out.Reset()
	refused := rep
	refused.Removed = 0 // the safeguard refused: the error says why, the report must not say that there is nothing to do
	printDuplicates(&out, refused, true, &cfg)
	if got := out.String(); !strings.Contains(got, "nothing was removed") || strings.Contains(got, "nothing to remove") {
		t.Errorf("%s", got)
	}

	out.Reset()
	cfg.Sync.SkipDuplicates = false
	printDuplicates(&out, rep, true, &cfg)
	if got := out.String(); !strings.Contains(got, "WARNING: sync.skip_duplicates is off") || !strings.Contains(got, "in the mailbox") {
		t.Errorf("copies that the next sync brings back are said so, in the mailbox as well:\n%s", got)
	}

	out.Reset()
	printDuplicates(&out, model.DuplicateReport{Messages: 10}, false, &cfg)
	if got := out.String(); !strings.Contains(got, "nothing to remove") || strings.Contains(got, "WARNING") || strings.Contains(got, "-apply") {
		t.Errorf("%s", got)
	}
}

func TestARemovalOfSurprisinglyManyCopiesIsRefusedUnlessAllowed(t *testing.T) {
	cfg := config.Default() // refuses more than 1,000 messages and more than 10 % of the index
	for name, c := range map[string]struct {
		remove, total int64
		allow, refuse bool
	}{
		"a few":                       {500, 1000, false, false},
		"many, but a small part":      {1674, 48756, false, false},
		"many and a large part":       {20000, 133000, false, true},
		"many and a large part, ok":   {20000, 133000, true, false},
		"a large part of a small one": {600, 1000, false, false},
	} {
		err := massGuard(&cfg, c.allow)(model.DuplicateReport{Remove: c.remove, Messages: c.total})
		if (err != nil) != c.refuse {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && (!strings.Contains(err.Error(), "-allow-mass-delete") || !strings.Contains(err.Error(), "20,000")) {
			t.Errorf("%s: the refusal says what to do: %v", name, err)
		}
	}
}

func TestTheUsageListsTheDedupeCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "dedupe") {
		t.Errorf("%d %s", code, out.String())
	}
	out.Reset()
	if code := run([]string{"dedupe", "-nonsense"}, &out, &errOut); code != 2 {
		t.Errorf("a flag that does not exist: %d", code)
	}
}
