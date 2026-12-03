package main

import (
	"bytes"
	"strings"
	"testing"

	"maillens/internal/config"
	"maillens/internal/model"
)

func TestTheSendersReportSaysWhatWouldChangeAndWhatStaysAndWhatToDo(t *testing.T) {
	rep := model.SenderReport{
		Messages: 44908, NoAddress: 11824, ByStore: map[string]int64{`pst:b`: 800, `pst:a`: 11024},
		OwnName: 11000, OtherName: 824, Fix: 11000,
		OtherNames: []model.NameCount{{Name: "Tanaka Hiro", N: 500}, {Name: "", N: 24}},
	}
	var out bytes.Buffer
	printSenders(&out, rep, "me@example.com", false, false)
	got := out.String()
	for _, want := range []string{"44,908  messages in the index", "11,824  have a sender without an address", "11,024    in pst:a", "800    in pst:b",
		"11,000  of them: the sender's name is one that me@example.com has in the index", "824  of them: another name, or none",
		"500    Tanaka Hiro", "24    (no name)", "300    with other names",
		"nothing was changed", "to the 11,000 messages that have the name of the owner", "maillens fixsenders -apply", "back up the database",
		"The 824 messages with another name stay as they are", "maillens fixsenders -apply -all"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from:\n%s", want, got)
		}
	}
	if strings.Index(got, "in pst:a") > strings.Index(got, "in pst:b") {
		t.Errorf("the stores are listed in order:\n%s", got)
	}

	out.Reset()
	rep.Fixed = 11000
	printSenders(&out, rep, "me@example.com", true, false)
	if got := out.String(); !strings.Contains(got, "changed 11,000 messages: they show me@example.com as the sender now") || strings.Contains(got, "nothing was changed") {
		t.Errorf("%s", got)
	}

	out.Reset()
	rep.Fixed, rep.Fix = 0, 0 // an apply when no message has the name of the owner: nothing was changed, and -all is offered
	printSenders(&out, rep, "me@example.com", true, false)
	if got := out.String(); !strings.Contains(got, "nothing was changed: no message has the name of the owner") || strings.Contains(got, "nothing to change") || !strings.Contains(got, "-apply -all") {
		t.Errorf("%s", got)
	}

	out.Reset()
	printSenders(&out, model.SenderReport{Messages: 10}, "me@example.com", true, true) // a second apply: all of them have one
	if got := out.String(); !strings.Contains(got, "nothing to change: every sender has an address") || strings.Contains(got, "nothing was changed") {
		t.Errorf("%s", got)
	}
}

func TestTheSendersReportOfAnIndexWithoutTheOwnersNameOffersAll(t *testing.T) {
	rep := model.SenderReport{Messages: 10, NoAddress: 3, ByStore: map[string]int64{`pst:a`: 3}, OtherName: 3, OtherNames: []model.NameCount{{Name: "Bob Roe", N: 3}}}
	var out bytes.Buffer
	printSenders(&out, rep, "me@example.com", false, false)
	got := out.String()
	if !strings.Contains(got, "no message has the name of the owner") || !strings.Contains(got, "fixsenders -apply -all") {
		t.Errorf("%s", got)
	}
	if strings.Contains(got, "with other names") {
		t.Errorf("every other name is listed already: %s", got)
	}
}

func TestTheSendersReportWithAllDoesNotOfferAllAgain(t *testing.T) {
	rep := model.SenderReport{Messages: 10, NoAddress: 3, ByStore: map[string]int64{`pst:a`: 3}, OtherName: 3, Fix: 3, OtherNames: []model.NameCount{{Name: "Bob Roe", N: 3}}}
	var out bytes.Buffer
	printSenders(&out, rep, "me@example.com", false, true)
	if got := out.String(); strings.Contains(got, "stay as they are") {
		t.Errorf("with -all they do not stay: %s", got)
	}
}

func TestTheSendersReportOfAnIndexWhoseSendersAllHaveAnAddress(t *testing.T) {
	var out bytes.Buffer
	printSenders(&out, model.SenderReport{Messages: 10}, "me@example.com", false, false)
	got := out.String()
	if !strings.Contains(got, "nothing to change: every sender has an address") || strings.Contains(got, "-apply") {
		t.Errorf("%s", got)
	}
}

func TestTheOwnersAddressComesFromTheFlagOrTheConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Auth.OwnerEmail = "owner@example.com"
	if got, err := ownerAddress(&cfg, ""); err != nil || got != "owner@example.com" {
		t.Errorf("the config: %q %v", got, err)
	}
	if got, err := ownerAddress(&cfg, "  Other@Example.com "); err != nil || got != "other@example.com" {
		t.Errorf("the flag wins, in lower case: %q %v", got, err)
	}
	cfg.Auth.OwnerEmail = ""
	if _, err := ownerAddress(&cfg, ""); err == nil || !strings.Contains(err.Error(), "auth.owner_email") || !strings.Contains(err.Error(), "-as") {
		t.Errorf("without an address the error says where to give one: %v", err)
	}
	for _, bad := range []string{"-", "jane", "a@b@c"} {
		if _, err := ownerAddress(&cfg, bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func TestTheUsageListsTheFixSendersCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "fixsenders") {
		t.Errorf("%d: %s", code, out.String())
	}
}
