//go:build qadefects

package planrun

// Added by QA Engineer (PATCH-DASH-001 slice 9). These tests are RED on purpose: each
// one states what the FRD or the ADD requires and the implementation does not do.
// They sit behind the build tag qadefects so that the normal run and CI stay green.
// Run them with: go test -tags qadefects -run 'QADefect' ./internal/maintenance/planrun
// Each DEF number is the one in docs/qa/PATCH-DASH-001-s9-qa-report.md.

import (
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// DEF-1, ADD 6.5: "Nothing to do. No security updates are available."
func TestRun_PD_AC033_QADefect_ProvenNoneReadsNothingToDo(t *testing.T) {
	q := newQAWorld(t, []pkg{{name: "plain-b", before: "1", after: "2", upgradable: true}})
	rec, _, _ := q.run(t)
	if want := "Nothing to do. No security updates are available."; !strings.HasPrefix(rec.Summary, want) {
		t.Errorf("[AC-033] ADD 6.5 first line is %q, got %q", want, rec.Summary)
	}
}

// DEF-2, FR-036 and ADD 6.5: the first line gives the number not installed and the way
// to install them ("Use Patch everything."), also when other updates were installed.
func TestRun_PD_AC077_QADefect_LeftOutResultsSayHowToInstallThem(t *testing.T) {
	nothing := newQAWorld(t, kernelPkgs(2))
	rec, _, _ := nothing.run(t)
	if !strings.Contains(rec.Summary, "Use Patch everything.") {
		t.Errorf("[AC-077] nothing installed, 2 left out: no way to install them in %q", rec.Summary)
	}
	mixed := newQAWorld(t, append(secPkgs(1), kernelPkgs(1)...))
	rec, _, _ = mixed.run(t)
	if !strings.Contains(rec.Summary, "Use Patch everything.") {
		t.Errorf("[AC-077] installed, 1 left out: no way to install it in %q", rec.Summary)
	}
}

// DEF-3, FR-031 and AC-029: an installed result lists the packages with old and new
// versions (ADD 6.5: "curl 8.14.1-2 -> 8.14.1-3").
func TestRun_PD_AC029_QADefect_InstalledResultListsVersionChanges(t *testing.T) {
	q := newQAWorld(t, secPkgs(2))
	rec, _, _ := q.run(t)
	if rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("result %q", rec.Result)
	}
	if !strings.Contains(rec.Summary, "sec-001 1 -> 2") {
		t.Errorf("[AC-029] the first line must list the changes with old and new version: %q", rec.Summary)
	}
}

// DEF-4, FR-036, SEC-013 and ADD 6.5: the result names the sources of the security
// lists ("Security lists from: ...").
func TestRun_PD_AC033_QADefect_ResultNamesTheSecurityListSources(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	rec, _, _ := q.run(t)
	if !strings.Contains(rec.Summary, "Security lists from:") {
		t.Errorf("[AC-033] no source is named in %q", rec.Summary)
	}
}

// DEF-5, FRD section 6 R11: for Security only the last sentence reads "Use Patch
// everything." There is nothing to select.
func TestRun_PD_AC045_QADefect_SecurityOnlyR11DoesNotTellToSelect(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.extraP, q.extraNew = "Inst helper-lib (3 Debian:13.8/stable [all])\n", 1
	rec, _, _ := q.run(t)
	if rec.Refusal != models.RefusedNeedsOthers {
		t.Fatalf("refusal %q", rec.Refusal)
	}
	if strings.Contains(rec.Summary, "Select them too") {
		t.Errorf("[AC-045] Security only has nothing to select: %q", rec.Summary)
	}
}

// DEF-6, FR-058: a held member that makes a family incomplete must be named, also when
// it is current (no newer version offered).
func TestRun_PD_AC075_QADefect_ACurrentHeldMemberIsNamed(t *testing.T) {
	q := newQAWorld(t, []pkg{
		{name: "sec-a", before: "1", after: "2", security: true, inP: true, upgradable: true},
		{name: "zfsutils-linux", before: "1", after: "2", security: true, upgradable: true},
		{name: "zfs-dkms", before: "1", after: "1", held: true},
	})
	rec, _, _ := q.run(t)
	if rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("result %q: %s", rec.Result, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "zfs-dkms") {
		t.Errorf("[AC-075] the held member that keeps zfsutils-linux out must be named: %q", rec.Summary)
	}
}
