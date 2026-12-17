//go:build linux && aptfixture

package planrun

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Real-apt fixtures of the fix round after the security review of slice 9: C35 (a
// stopped install leaves no dpkg behind) and C36 (a pinned security update is named
// as one that was not installed).

// stopInstallHost forwards to the real host and cancels the run's context a few
// seconds after the install command has started, while dpkg is inside a maintainer
// script. The older fixtures cancel before a command starts and so never stop a
// running dpkg (S9-01).
type stopInstallHost struct {
	maintenance.Host
	cancel context.CancelFunc
	hit    bool
	// seen is set when the postinst was seen to start within the bound.
	seen chan bool
	// cancelledAt is the time of the cancel in nanoseconds, 0 before it.
	cancelledAt atomic.Int64
}

// stopWhenTheScriptRuns cancels the run once the postinst has written its marker, and
// after 60 seconds at the latest, so that a script that never starts fails the test and
// does not hang it.
func (h *stopInstallHost) stopWhenTheScriptRuns() {
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(slowStartedFile); err == nil {
			time.Sleep(500 * time.Millisecond)
			h.cancelledAt.Store(time.Now().UnixNano())
			h.cancel()
			h.seen <- true
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.cancel()
	h.seen <- false
}

func (h *stopInstallHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	args := strings.Join(cmd.Args(), " ")
	if strings.Contains(args, "--trivial-only") && strings.Contains(args, " install ") && !strings.Contains(args, "--download-only") {
		h.hit = true
		go h.stopWhenTheScriptRuns()
	}
	return h.Host.Run(ctx, cmd)
}

// C35: the install is stopped while the postinst of a package sleeps. When the run
// returns, no dpkg, apt or script process is alive, the locks are free, the record
// says interrupted (never installed) and names the marks, and a Repair that starts
// at once succeeds. With apt's default pty dpkg ran in a group of its own that the
// runner neither signalled nor waited for: the run returned at once and Repair
// failed for as long as the script went on.
func TestApt_PD_AC076_C35_AStoppedInstallLeavesNoDpkgAliveAndRepairWorksAtOnce(t *testing.T) {
	w := newAptWorld(t)
	w.addSlow()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &memStore{t: t}
	worker := NewProduction(store, nil, nil, nil)
	host := &stopInstallHost{Host: worker.Host, cancel: cancel, seen: make(chan bool, 1)}
	worker.Host = host
	rec, err := worker.Run(ctx, request())
	returned := time.Now()
	if !host.hit {
		t.Fatalf("[AC-076] the install command never started: %q\n%s", rec.Summary, rec.Output)
	}
	if !<-host.seen {
		t.Fatalf("[AC-076] the postinst never started within the bound\n%s", rec.Output)
	}
	if err == nil || rec.Outcome != "interrupted" || rec.Result == maintenance.PlanResultInstalled {
		t.Fatalf("[AC-076] outcome %q result %q err %v: a stopped install is interrupted and never installed\n%s", rec.Outcome, rec.Result, err, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "marked as manually installed") {
		t.Errorf("[AC-076] the text of a stop after the install started must name the marks: %q", rec.Summary)
	}
	// The bound counts from the cancel: the refresh, the plan and the download before the
	// install take as long as a loaded host makes them, and are not what is tested.
	if took := returned.Sub(time.Unix(0, host.cancelledAt.Load())); took > (slowSeconds-10)*time.Second {
		t.Errorf("[AC-076] the run ended %s after the cancel: the stop must end the script, not wait for it", took)
	}
	if alive := aliveProcesses(); len(alive) > 0 {
		t.Fatalf("[AC-076] processes are still alive after the run returned: %v", alive)
	}
	requireLocksFree(t)
	if err := os.WriteFile(slowSkipFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.repairLikeTheHelper()
	if err := w.healthy(); err != nil {
		t.Errorf("[AC-076] after the repair: %v", err)
	}
	if got := w.version("slow-a"); got != "2" {
		t.Errorf("[AC-076] slow-a is %q after the repair, want 2", got)
	}
}

// repairLikeTheHelper runs the steps of the helper's own Repair (worker.go): dpkg
// --configure -a, then the audit and apt-get check, and only if one of them fails
// apt-get --fix-broken install, configure again and the same proof. Every step must
// succeed. A stop in the middle of an unpack leaves a state that only --fix-broken
// install repairs, so the fixture must not rely on --configure alone (S9-16).
func (w *aptWorld) repairLikeTheHelper() {
	w.t.Helper()
	configure := []string{"--force-confold", "--force-confdef", "--configure", "-a"}
	sound := func() error {
		if out, err := w.try("dpkg", "--audit"); err != nil || strings.TrimSpace(out) != "" {
			return fmt.Errorf("dpkg --audit: %v %q", err, out)
		}
		if out, err := w.try("apt-get", "check"); err != nil {
			return fmt.Errorf("apt-get check: %v %s", err, out)
		}
		return nil
	}
	out, err := w.try("dpkg", configure...)
	if err == nil {
		err = sound()
	}
	if err == nil {
		return
	}
	w.t.Logf("[AC-076] configure alone was not enough (%v %s); running --fix-broken install", err, out)
	fix := []string{"-y", "--no-remove", "-o", "DPkg::Lock::Timeout=120", "-o", "Acquire::Retries=0", "-o", "Dpkg::Options::=--force-confold", "-o", "Dpkg::Options::=--force-confdef", "--fix-broken", "install"}
	if out, ferr := w.try("apt-get", fix...); ferr != nil {
		w.t.Fatalf("[AC-076] a Repair that starts at once must succeed: --fix-broken install: %v\n%s", ferr, out)
	}
	if out, cerr := w.try("dpkg", configure...); cerr != nil {
		w.t.Fatalf("[AC-076] configure after the fix: %v\n%s", cerr, out)
	}
	if serr := sound(); serr != nil {
		w.t.Fatalf("[AC-076] after the repair: %v", serr)
	}
}

// C36: a plain pin keeps a security update back. The result names it as a security
// update that was not installed, with the reason and the way out, and never calls it
// "not part of the security set".
func TestApt_PD_AC077_C36_APinnedSecurityUpdateIsNamedAsNotInstalled(t *testing.T) {
	w := newAptWorld(t)
	onlySecA(t, w)
	if err := os.WriteFile(worldPrefsFile, []byte("Package: sec-a\nPin: version 1\nPin-Priority: 1001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec, err, _ := runProduction(t, w)
	if err != nil {
		t.Fatalf("[AC-077] err %v\n%s", err, rec.Summary)
	}
	if got := w.version("sec-a"); got != "1" {
		t.Errorf("[AC-077] sec-a is %q: a pinned package must not be moved", got)
	}
	for _, want := range []string{"security update", "not installed", "sec-a", "Use Patch everything."} {
		if !strings.Contains(rec.Summary, want) {
			t.Errorf("[AC-077] the summary lacks %q:\n%s", want, rec.Summary)
		}
	}
	if strings.Contains(rec.Summary, "not part of the security set") {
		t.Errorf("[AC-077] a pinned security update was called not part of the security set:\n%s", rec.Summary)
	}
}
