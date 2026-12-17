//go:build linux && aptfixture

package planrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Real-apt tests of the Security only worker (PATCH-DASH-001 slice 9). The same
// containers and guards as the plan library's fixtures: the worker runs over real
// apt and dpkg, with file: repositories and no network, on bookworm and trixie.

func runProduction(t *testing.T, w *aptWorld) (maintenance.PlanRecord, error, *memStore) {
	t.Helper()
	store := &memStore{t: t}
	worker := NewProduction(store, nil, nil, nil)
	rec, err := worker.Run(context.Background(), request())
	return rec, err, store
}

func requireLocksFree(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	locks, err := maintenance.NewLinuxHost().TakeLocks(ctx)
	if err != nil {
		t.Fatalf("the package locks are still held after the run: %v", err)
	}
	_ = locks.Close()
}

// onlySecA republishes the security repository with sec-a alone, so nothing is
// left out and "none available" can be proven after sec-a is installed.
func onlySecA(t *testing.T, w *aptWorld) {
	t.Helper()
	native := strings.TrimSpace(w.run("dpkg", "--print-architecture"))
	w.publish(worldSecRepo, "Debian", "Debian-Security", "stable-security", w.codename()+"-security", native, []offer{{"sec-a", "2", "all", "sec", ""}})
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
}

func TestApt_PD_AC031_SecurityOnlyInstallsOnlyTheSecurityPackage(t *testing.T) {
	w := newAptWorld(t)
	rec, err, store := runProduction(t, w)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-031] result %q refusal %q step %q err %v\n%s\n%s", rec.Result, rec.Refusal, rec.Step, err, rec.Summary, rec.Output)
	}
	if got := w.version("sec-a"); got != "2" {
		t.Errorf("[AC-031] sec-a is %q, want 2", got)
	}
	for _, name := range []string{"plain-b", "zfs-dkms", "grub-fix", "shim-fix"} {
		if got := w.version(name); got != "1" {
			t.Errorf("[AC-031] %s is %q, want 1: Security only installs the security package alone", name, got)
		}
	}
	if rec.LeftOutCount < 1 || !strings.Contains(strings.Join(rec.LeftOutNames, " "), "zfs-dkms") {
		t.Errorf("[AC-031] the kernel-class package must be left out and named: %d %v", rec.LeftOutCount, rec.LeftOutNames)
	}
	if store.final == nil {
		t.Error("[AC-031] no final record")
	}
	if err := w.healthy(); err != nil {
		t.Errorf("[AC-031] %v", err)
	}
	requireLocksFree(t)
	if out, _ := w.try("apt-mark", "showmanual", "sec-a"); !strings.Contains(out, "sec-a") {
		t.Errorf("[AC-031] sec-a was installed manually before; its mark must be the same after: %q", out)
	}
}

func TestApt_PD_AC033_AfterTheInstallNothingIsLeftAndNoneIsProven(t *testing.T) {
	w := newAptWorld(t)
	onlySecA(t, w)
	first, err, _ := runProduction(t, w)
	if err != nil || first.Result != maintenance.PlanResultInstalled || first.LeftOutCount != 0 {
		t.Fatalf("[AC-033] first run: %q %v left out %d\n%s", first.Result, err, first.LeftOutCount, first.Output)
	}
	second, err, _ := runProduction(t, w)
	if err != nil || second.Result != maintenance.PlanResultNothing || !second.Quiet() {
		t.Fatalf("[AC-033] second run: result %q err %v\n%s", second.Result, err, second.Summary)
	}
	if !strings.HasPrefix(second.Summary, "Nothing to do. No security updates are available.") {
		t.Errorf("[AC-033] proven none must say so: %q", second.Summary)
	}
	if got := w.version("plain-b"); got != "1" {
		t.Errorf("[AC-033] plain-b is %q: an ordinary update is not a security update", got)
	}
}

func TestApt_PD_AC033_LeftOutUpdatesAreNamedInsteadOfNoneAvailable(t *testing.T) {
	w := newAptWorld(t)
	if first, err, _ := runProduction(t, w); err != nil || first.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-033] first run: %q %v", first.Result, err)
	}
	second, err, _ := runProduction(t, w)
	if err != nil || second.Result != maintenance.PlanResultNothing {
		t.Fatalf("[AC-033] second run: %q %v", second.Result, err)
	}
	if strings.Contains(second.Summary, "No security updates are available") || second.LeftOutCount < 1 {
		t.Errorf("[AC-033] zfs-dkms is still offered by the security list and left out; the summary must not claim none: %q (%d)", second.Summary, second.LeftOutCount)
	}
}

func TestApt_PD_AC040_AFailedRefreshRefusesAndChangesNothing(t *testing.T) {
	w := newAptWorld(t)
	if err := os.Remove(filepath.Join(worldSecRepo, "Release")); err != nil {
		t.Fatal(err)
	}
	rec, err, _ := runProduction(t, w)
	if err != nil {
		t.Fatalf("[AC-052] a refusal is no error: %v", err)
	}
	if rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedRefreshFailed {
		t.Fatalf("[AC-052] result %q refusal %q\n%s", rec.Result, rec.Refusal, rec.Output)
	}
	if got := w.version("sec-a"); got != "1" {
		t.Errorf("[AC-052] sec-a is %q after a refused run", got)
	}
	if err := w.healthy(); err != nil {
		t.Errorf("[AC-052] %v", err)
	}
	requireLocksFree(t)
}

func TestApt_PD_AC075_APinnedFamilyMemberLeavesTheFamilyOut(t *testing.T) {
	w := newAptWorld(t)
	if err := os.WriteFile(worldPrefsFile, []byte("Package: shim-fix\nPin: version 1\nPin-Priority: 1001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err, _ := runProduction(t, w)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-075] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if got := w.version("grub-fix"); got != "1" {
		t.Errorf("[AC-075] grub-fix is %q: its family member shim-fix is pinned, so the family stays out", got)
	}
	if !strings.Contains(strings.Join(rec.LeftOutNames, " "), "grub-fix") {
		t.Errorf("[AC-075] grub-fix must be named as left out: %v", rec.LeftOutNames)
	}
	if got := w.version("sec-a"); got != "2" {
		t.Errorf("[AC-075] sec-a is %q, want 2", got)
	}
}

// countingHost forwards to the real host and, when cancelAt is reached, cancels the
// run's context just before that command starts, as a service stop would.
type countingHost struct {
	maintenance.Host
	cancelAt int
	cancel   context.CancelFunc
	ran      []string
}

func (h *countingHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	h.ran = append(h.ran, cmd.Path()+" "+strings.Join(cmd.Args(), " "))
	if h.cancelAt > 0 && len(h.ran) == h.cancelAt {
		h.cancel()
	}
	return h.Host.Run(ctx, cmd)
}

func newCountingWorker(t *testing.T, store Store, h *countingHost) *Worker {
	t.Helper()
	worker := NewProduction(store, nil, nil, nil)
	h.Host = worker.Host
	worker.Host = h
	return worker
}

// A stop at every command of a real run leaves dpkg and apt consistent, the locks
// free and a record that never says "installed" (AC-077).
func TestApt_PD_AC076_AStopAtEveryCommandLeavesAHealthyHostAndAHonestRecord(t *testing.T) {
	probe := newAptWorld(t)
	counter := &countingHost{}
	rec, err := newCountingWorker(t, &memStore{t: t}, counter).Run(context.Background(), request())
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-077] the counting run: %q %v\n%s", rec.Result, err, rec.Output)
	}
	total := len(counter.ran)
	installIdx := 0
	for i, c := range counter.ran {
		if strings.Contains(c, "--trivial-only") && strings.Contains(c, " install ") && !strings.Contains(c, "--download-only") {
			installIdx = i + 1
		}
	}
	if total < 12 || installIdx == 0 {
		t.Fatalf("[AC-077] %d commands, install at %d: the run is not the one this test counts", total, installIdx)
	}
	_ = probe

	for k := 1; k <= total; k++ {
		w := newAptWorld(t)
		ctx, cancel := context.WithCancel(context.Background())
		h := &countingHost{cancelAt: k, cancel: cancel}
		store := &memStore{t: t}
		rec, _ := newCountingWorker(t, store, h).Run(ctx, request())
		cancel()
		if store.final == nil {
			t.Errorf("[AC-077] stop at %d (%s): no final record", k, h.ran[k-1])
			continue
		}
		if rec.Result == maintenance.PlanResultInstalled {
			t.Errorf("[AC-077] stop at %d (%s): the record says installed", k, h.ran[k-1])
		}
		if k < installIdx && w.version("sec-a") != "1" {
			t.Errorf("[AC-077] stop at %d (%s), before the install: sec-a is %q", k, h.ran[k-1], w.version("sec-a"))
		}
		if err := w.healthy(); err != nil {
			t.Errorf("[AC-077] stop at %d (%s): %v", k, h.ran[k-1], err)
		}
		requireLocksFree(t)
	}
}
