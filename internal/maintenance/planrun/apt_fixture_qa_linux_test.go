//go:build linux && aptfixture

package planrun

// Added by QA Engineer (PATCH-DASH-001 slice 9). Real-apt fixtures for the duties and
// conditions of slice 9 that the developer's six fixtures leave to the library: the
// automatic marks (AC-029), the dpkg journal (C18), a moved apt directory and the
// stock DietPi cache setting (C34), all through the whole worker run.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

const qaAptConf = "/etc/apt/apt.conf.d/99riot-s9qa"

// failMarksHost forwards everything to the real host except apt-mark, which fails.
type failMarksHost struct {
	maintenance.Host
	marks int
}

func (h *failMarksHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	if strings.HasSuffix(cmd.Path(), "apt-mark") {
		h.marks++
		// The host owns the lock descriptors of a locked command. A command that is not
		// run must still close them, or this process keeps the package locks.
		for _, f := range cmd.Files() {
			_ = f.Close()
		}
		return maintenance.PlanOutput{ExitCode: 100, Stderr: "E: simulated failure of apt-mark"}, nil
	}
	return h.Host.Run(ctx, cmd)
}

// Covers AC-029 (duty "RestoreMarks failure"): a failed `apt-mark auto` leaves the run
// installed, and the result names what may now be marked as manually installed.
func TestApt_PD_AC029_QA_AFailedMarkRestoreStaysInstalledAndSaysSo(t *testing.T) {
	w := newAptWorld(t)
	w.run("apt-mark", "auto", "sec-a")
	store := &memStore{t: t}
	worker := NewProduction(store, nil, nil, nil)
	host := &failMarksHost{Host: worker.Host}
	worker.Host = host
	rec, err := worker.Run(context.Background(), request())
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-029] result %q refusal %q err %v\n%s\n%s", rec.Result, rec.Refusal, err, rec.Summary, rec.Output)
	}
	if host.marks == 0 {
		t.Fatalf("[AC-029] the install turned an automatic package manual, so apt-mark must have been tried")
	}
	if !strings.Contains(rec.Summary, "manually installed") || !strings.Contains(rec.Summary, "sec-a") {
		t.Errorf("[AC-029] the result must name the packages that may now be marked as manual: %q", rec.Summary)
	}
	if got := w.version("sec-a"); got != "2" {
		t.Errorf("[AC-029] sec-a is %q, want 2", got)
	}
}

// Covers AC-076 (C18) through the whole run: a dpkg journal file refuses with R14 before
// any list is refreshed, the file stays as it was, and nothing is installed.
func TestApt_PD_AC076_QA_ADpkgJournalRefusesTheWholeRunAndStaysUntouched(t *testing.T) {
	w := newAptWorld(t)
	journal := "/var/lib/dpkg/updates/0001"
	if err := os.MkdirAll(filepath.Dir(journal), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journal, []byte("Package: sec-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(journal) })
	rec, err, _ := runProduction(t, w)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPackageStateBroke {
		t.Fatalf("[AC-076] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	data, rerr := os.ReadFile(journal)
	if rerr != nil || string(data) != "Package: sec-a\n" {
		t.Errorf("[AC-076] the unfinished state must stay untouched: %q %v", data, rerr)
	}
	requireLocksFree(t)
	// dpkg cannot read its database while the odd journal file is there, so the version
	// is read only after the file is gone.
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	if got := w.version("sec-a"); got != "1" {
		t.Errorf("[AC-076] sec-a is %q: nothing may be installed", got)
	}
}

// Covers AC-061 (C34) through the whole run: a moved lists directory refuses with R16.
func TestApt_PD_AC061_QA_AMovedListsDirectoryRefusesTheWholeRun(t *testing.T) {
	w := newAptWorld(t)
	conf := "Dir::State::lists \"/var/lib/apt/riot-s9qa-lists/\";\n"
	if err := os.WriteFile(qaAptConf, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(qaAptConf); _ = os.RemoveAll("/var/lib/apt/riot-s9qa-lists") })
	rec, err, _ := runProduction(t, w)
	if err != nil || rec.Result != maintenance.PlanResultRefused {
		t.Fatalf("[AC-061] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if got := w.version("sec-a"); got != "1" {
		t.Errorf("[AC-061] sec-a is %q: nothing may be installed with a moved directory", got)
	}
	requireLocksFree(t)
}

// Covers AC-061 (C34) through the whole run: the stock DietPi setting works, and apt
// never creates or opens /tmp/apt.
func TestApt_PD_AC061_QA_TheStockDietPiCacheSettingRunsAndNeverTouchesTheForeignParent(t *testing.T) {
	w := newAptWorld(t)
	conf := "Dir::Cache \"/tmp/apt\";\nDir::Cache::archives \"/var/cache/apt/archives\";\nDir::Cache::pkgcache \"\";\nDir::Cache::srcpkgcache \"\";\nAcquire::GzipIndexes \"true\";\n"
	if err := os.WriteFile(qaAptConf, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(qaAptConf) })
	_ = os.RemoveAll("/tmp/apt")
	rec, err, _ := runProduction(t, w)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-061] result %q refusal %q err %v\n%s\n%s", rec.Result, rec.Refusal, err, rec.Summary, rec.Output)
	}
	if _, serr := os.Stat("/tmp/apt"); serr == nil {
		t.Errorf("[AC-061] /tmp/apt was created: the foreign cache parent must never be used")
	}
	if got := w.version("sec-a"); got != "2" {
		t.Errorf("[AC-061] sec-a is %q, want 2", got)
	}
}
