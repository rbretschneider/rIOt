//go:build linux && aptfixture

package planrun

import (
	"context"
	"os"
	"strings"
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
	after  time.Duration
	hit    bool
}

func (h *stopInstallHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	args := strings.Join(cmd.Args(), " ")
	if strings.Contains(args, "--trivial-only") && strings.Contains(args, " install ") && !strings.Contains(args, "--download-only") {
		h.hit = true
		time.AfterFunc(h.after, h.cancel)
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
	host := &stopInstallHost{Host: worker.Host, cancel: cancel, after: 4 * time.Second}
	worker.Host = host
	started := time.Now()
	rec, err := worker.Run(ctx, request())
	took := time.Since(started)
	if !host.hit {
		t.Fatalf("[AC-076] the install command never started: %q\n%s", rec.Summary, rec.Output)
	}
	if err == nil || rec.Outcome != "interrupted" || rec.Result == maintenance.PlanResultInstalled {
		t.Fatalf("[AC-076] outcome %q result %q err %v: a stopped install is interrupted and never installed\n%s", rec.Outcome, rec.Result, err, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "marked as manually installed") {
		t.Errorf("[AC-076] the text of a stop after the install started must name the marks: %q", rec.Summary)
	}
	if took > (slowSeconds-5)*time.Second {
		t.Errorf("[AC-076] the run took %s: the stop must end the script, not wait for it", took)
	}
	if alive := aliveProcesses(); len(alive) > 0 {
		t.Fatalf("[AC-076] processes are still alive after the run returned: %v", alive)
	}
	requireLocksFree(t)
	if err := os.WriteFile(slowSkipFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := w.try("dpkg", "--configure", "-a"); err != nil {
		t.Fatalf("[AC-076] a Repair that starts at once must succeed: %v\n%s", err, out)
	}
	if err := w.healthy(); err != nil {
		t.Errorf("[AC-076] after the repair: %v", err)
	}
	if got := w.version("slow-a"); got != "2" {
		t.Errorf("[AC-076] slow-a is %q after the repair, want 2", got)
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
