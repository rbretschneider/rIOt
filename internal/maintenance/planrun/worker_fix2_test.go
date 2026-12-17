package planrun

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Fix round 2: the texts of a failed proof after the install (DEF-8) and the wording
// of ADD 6.5 for one held update.

var twoItems = []maintenance.PlanItem{
	{Token: "sec-a", Before: "1", After: "2"},
	{Token: "sec-b", Before: "3", After: "4"},
}

// Covers AC-049 (DEF-8): a result that differs names the packages, at most the
// bounded number, then "and N more".
func TestVerifyFailedSummary_PD_AC049_ADifferenceNamesThePackagesAndIsBounded(t *testing.T) {
	got := verifyFailedSummary(&maintenance.InstallDifference{Names: []string{"a", "b"}, Detail: "packages differ"}, twoItems)
	if got != "Failed: the result differs from the plan: a, b. Use Repair package state." {
		t.Errorf("[AC-049] text %q", got)
	}
	var many []string
	for i := 0; i < 25; i++ {
		many = append(many, fmt.Sprintf("pkg-%02d", i))
	}
	got = verifyFailedSummary(&maintenance.InstallDifference{Names: many}, twoItems)
	if !strings.Contains(got, "pkg-00") || !strings.Contains(got, " and ") || !strings.Contains(got, " more.") || strings.Contains(got, "pkg-24") {
		t.Errorf("[AC-049] a long list must be cut with \"and N more\": %q", got)
	}
}

// Covers AC-049 (DEF-8): a check that did not finish says that the packages were
// installed and lists the changes.
func TestVerifyFailedSummary_PD_AC049_AnUnfinishedCheckListsTheChanges(t *testing.T) {
	got := verifyFailedSummary(&maintenance.InstallDifference{Detail: "apt-get check failed", CheckUnfinished: true}, twoItems)
	want := "Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state.\nInstalled: sec-a 1 -> 2, sec-b 3 -> 4."
	if got != want {
		t.Errorf("[AC-049] text %q, want %q", got, want)
	}
}

// Covers AC-049 (DEF-8): when what was installed cannot be read, the text says so.
func TestVerifyFailedSummary_PD_AC049_AnUnreadableStateSaysSo(t *testing.T) {
	got := verifyFailedSummary(errors.New("dpkg-query failed"), twoItems)
	want := "Failed: the packages were installed, but the check afterwards did not finish. Use Repair package state.\nrIOt could not read what was installed."
	if got != want {
		t.Errorf("[AC-049] text %q, want %q", got, want)
	}
}

// Covers AC-049: a check that ran and failed, with no package named, still does not
// claim that the check did not finish.
func TestVerifyFailedSummary_PD_AC049_AFailedCheckIsNotAnUnfinishedCheck(t *testing.T) {
	got := verifyFailedSummary(&maintenance.InstallDifference{Detail: "apt-get check failed"}, twoItems)
	if strings.Contains(got, "did not finish") || !strings.Contains(got, "Use Repair package state.") {
		t.Errorf("[AC-049] text %q", got)
	}
}

// Covers AC-077 (ADD 6.5): one held update reads "They are held on this host.", the
// sentence of the ADD, not a singular of its own.
func TestRun_PD_AC077_ADD65_OneHeldUpdateUsesTheSentenceOfTheAdd(t *testing.T) {
	q := newQAWorld(t, []pkg{{name: "held-a", before: "1", after: "2", held: true, security: true}})
	rec, err, _ := q.run(t)
	if err != nil {
		t.Fatalf("[AC-077] err %v\n%s", err, rec.Summary)
	}
	if !strings.HasPrefix(rec.Summary, "1 security update was not installed. They are held on this host.") {
		t.Errorf("[AC-077] text %q", rec.Summary)
	}
}

// Covers AC-033 (ADD 6.5, mutation R8): sources without a key sentence still give the
// line "Security lists from: SOURCE."
func TestResultText_PD_AC033_ASourcesLineWithoutAKey(t *testing.T) {
	got := nothingSummary(resultFacts{sources: "deb.example"})
	if !strings.Contains(got, "\nSecurity lists from: deb.example.") {
		t.Errorf("[AC-033] text %q", got)
	}
}

// Covers AC-076 and S9-12: an install that the runner marks interrupted because a
// process outlived apt, without a timeout, is not described as a timeout.
func TestRun_PD_AC076_S912_AnInterruptWithoutATimeoutDoesNotSayItRanOutOfTime(t *testing.T) {
	w := newWorld(t)
	w.installOut = maintenance.PlanOutput{Interrupted: true}
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil || rec.Result != maintenance.PlanResultFailed {
		t.Fatalf("[AC-076] result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	if strings.Contains(rec.Summary, "in time") || !strings.Contains(rec.Summary, "was stopped before it ended") || !strings.Contains(rec.Summary, "Use Repair package state") {
		t.Errorf("[AC-076] text %q", rec.Summary)
	}
}
