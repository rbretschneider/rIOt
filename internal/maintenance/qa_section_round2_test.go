package maintenance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8, second round). Probes that close the
// gaps the mutation checks of commit bc1aff4 left open. Synthetic data only.

// fpHost changes the fingerprint at one chosen call, or fails it.
type fpHost struct {
	*scriptHost
	calls    int
	changeAt int
	failAt   int
}

func (h *fpHost) ConfigFingerprint() (string, error) {
	h.calls++
	if h.calls == h.failAt {
		return "", errors.New("unreadable")
	}
	if h.calls >= h.changeAt && h.changeAt > 0 {
		return "changed", nil
	}
	return "fp1", nil
}

func qa2ToDownloaded(t *testing.T, h Host, cfg SectionConfig, base *scriptHost) (*Section, *ConfirmedTarget) {
	t.Helper()
	ctx := context.Background()
	s, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := s.ReadState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := s.PlanFull(ctx, cs)
	if err != nil {
		t.Fatal(err)
	}
	tg, err := s.TargetSelected(ctx, fp, []string{"foo"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

// Covers AC-045: P is compared with T inside Prove. The engineer's test gives P a
// package that is not installed, which Resolve refuses before the comparison, so
// deleting the call to compareProof passes it.
func TestSection_PD_AC045_ProofOfADifferentVersionIsRefused(t *testing.T) {
	for name, proofText := range map[string]string{
		"another version": "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\nInst foo [1] (3 Debian:stable [amd64])\nConf foo (3 Debian:stable [amd64])\n",
		"nothing at all":  "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n",
	} {
		h, cfg := secWorld(t)
		saved := 0
		cfg.SavePlan = func(PlanView) error { saved++; return nil }
		p, _ := proofCommand([]string{"foo"})
		h.set(p, PlanOutput{Stdout: proofText})
		s, tg := runToTarget(t, h, cfg)
		if _, err := s.Prove(context.Background(), tg); RefusalCode(err) != PlanRefusePlanUnverified || saved != 0 {
			t.Errorf("[AC-045] %s: Prove = %v, saved %d, want R16 and nothing saved", name, err, saved)
		}
		_ = s.Close()
	}
}

// Covers AC-040: a download that does not end with exit 0 is a failed download.
func TestSection_PD_AC040_FailedDownloadDoesNotGoOn(t *testing.T) {
	h, cfg := secWorld(t)
	dl, _ := downloadCommand([]string{"foo"})
	h.set(dl, PlanOutput{ExitCode: 100, Stderr: "E: Failed to fetch\n"})
	s, tg := runToTarget(t, h, cfg)
	defer s.Close()
	c, err := s.Prove(context.Background(), tg)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Download(context.Background(), c); d != nil || RefusalCode(err) != ResultDownloadFailed {
		t.Errorf("[AC-040] Download after exit 100 = %v, %v, want %s", d, err, ResultDownloadFailed)
	}
}

// Covers AC-049 (S8-16): the fingerprint is compared again right before the install,
// and a fingerprint that cannot be read is R16, at the download and at the install.
func TestSection_PD_AC049_FingerprintIsCheckedAtEachStep(t *testing.T) {
	ctx := context.Background()
	// ReadState is call 1, Download call 2, Install call 3.
	for name, c := range map[string]struct {
		change, fail int
		stage        string
	}{
		"changed before the install":     {change: 3, stage: "install"},
		"unreadable at the download":     {fail: 2, stage: "download"},
		"unreadable before the install":  {fail: 3, stage: "install"},
		"changed before the download":    {change: 2, stage: "download"},
		"unreadable when state is read":  {fail: 1, stage: "state"},
		"changed between state and dump": {change: 2, stage: "download"},
	} {
		base, cfg := secWorld(t)
		h := &fpHost{scriptHost: base, changeAt: c.change, failAt: c.fail}
		if c.stage == "state" {
			s, err := OpenSection(ctx, h, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReadState(ctx); RefusalCode(err) != PlanRefusePlanUnverified {
				t.Errorf("[S8-16] %s: ReadState = %v", name, err)
			}
			_ = s.Close()
			continue
		}
		s, conf := qa2ToDownloaded(t, h, cfg, base)
		d, err := s.Download(ctx, conf)
		if c.stage == "download" {
			if d != nil || RefusalCode(err) != PlanRefusePlanUnverified {
				t.Errorf("[S8-16] %s: Download = %v, %v", name, d, err)
			}
			_ = s.Close()
			continue
		}
		if err != nil {
			t.Fatalf("%s: Download: %v", name, err)
		}
		a, err := s.Install(ctx, d)
		if a != nil || RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[S8-16] %s: Install = %v, %v, want R16 and no attempt", name, a, err)
		}
		if base.did(installOf(t, "foo")) {
			t.Errorf("[S8-16] %s: the install command ran", name)
		}
		_ = s.Close()
	}
}

// Covers AC-049: Verify refuses when dpkg --audit is not clean even though the
// versions match, the journal is empty and apt's check passes.
func TestSection_PD_AC049_VerifyReadsTheAudit(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	defer s.Close()
	c, _ := s.Prove(ctx, tg)
	d, _ := s.Download(ctx, c)
	a, err := s.Install(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	h.set(auditCommand(), PlanOutput{Stdout: "The following packages are only half configured, probably due to\nproblems configuring them the first time.\n foo  half\n"})
	v, err := s.Verify(ctx, a)
	var diff *InstallDifference
	if v != nil || !errors.As(err, &diff) || !strings.Contains(diff.Detail, "state is not sound") {
		t.Errorf("[AC-049] Verify with a dirty audit = %v, %v", v, err)
	}
}

// Covers AC-080 (S8-15): the early check judges the package state when the package
// lock is free, leaves it when the lock is busy, and a probe that fails is R16.
type probeFailHost struct{ *scriptHost }

func (probeFailHost) PackageLockBusy() (bool, error) { return false, errors.New("lock file unsafe") }

func TestSection_PD_AC080_EarlyCheckStateAndProbe(t *testing.T) {
	ctx := context.Background()
	broken := "The following packages are only half configured, probably due to\nproblems configuring them the first time.\n foo  half\n"
	h, cfg := secWorld(t)
	h.set(auditCommand(), PlanOutput{Stdout: broken})
	if err := EarlyCheck(ctx, h, cfg, nil); RefusalCode(err) != PlanRefuseStateBroken {
		t.Errorf("[S8-15] a dirty audit with a free lock: %v, want R14", err)
	}
	h.lockBusy = true
	if err := EarlyCheck(ctx, h, cfg, nil); err != nil {
		t.Errorf("[S8-15] a dirty audit while the lock is busy: %v, want none", err)
	}
	h2, cfg2 := secWorld(t)
	if err := EarlyCheck(ctx, probeFailHost{h2}, cfg2, nil); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[S8-15] a probe that fails: %v, want R16", err)
	}
}

// Covers AC-070 (S8-18): the budgets are the numbers of the ADD time table, and a
// command that takes its whole limit still leaves each step inside its budget.
// The engineer's test takes its bound from the same constants it checks, and its
// RestoreMarks case never runs the mark command.
func TestSection_PD_AC070_BudgetsAfterTheInstall(t *testing.T) {
	if limitState != 15*time.Second || limitCheck != 90*time.Second || limitMarks != 75*time.Second {
		t.Errorf("[AC-070] limits %s, %s, %s; the ADD table says 15 s, 90 s, 75 s", limitState, limitCheck, limitMarks)
	}
	ctx := context.Background()
	h, cfg := secWorld(t)
	h.texts[HostExtendedStates] = "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"
	s, tg := runToTarget(t, h, cfg)
	defer s.Close()
	c, _ := s.Prove(ctx, tg)
	d, _ := s.Download(ctx, c)
	a, err := s.Install(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	mark, _ := markAutoCommand([]string{"foo"})
	check := checkCommand()
	limits := map[string]time.Duration{}
	orig := h.fallback
	h.replies[check.Path+" "+strings.Join(check.Args, " ")] = PlanOutput{}
	h.fallback = func(key string) (PlanOutput, bool) {
		if key == mark.Path+" "+strings.Join(mark.Args, " ") {
			h.texts[HostExtendedStates] = "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"
			return PlanOutput{}, true
		}
		return orig(key)
	}
	lh := &limitHost{scriptHost: h, seen: limits}
	s.host = lh
	// Verify: the check command runs with 90 s, and the comparison within 15 s.
	if _, err := s.Verify(ctx, a); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got := limits[check.Path+" "+strings.Join(check.Args, " ")]; got != limitCheck {
		t.Errorf("[AC-070] apt-get check ran with %s, want %s", got, limitCheck)
	}
	// RestoreMarks: the mark command takes its whole limit, and the step stays in 75 s.
	h.texts[HostExtendedStates] = ""
	lh.advanceFor = "*"
	start := h.now
	if _, err := s.RestoreMarks(ctx, a); err != nil {
		t.Logf("RestoreMarks: %v", err)
	}
	if used := h.now.Sub(start); used > limitMarks {
		t.Errorf("[AC-070] RestoreMarks used %s of a budget of %s", used, limitMarks)
	}
	if _, ok := limits[mark.Path+" "+strings.Join(mark.Args, " ")]; !ok {
		t.Errorf("[AC-070] the mark command never ran, the case proves nothing")
	}
}

// limitHost records the limit of each command and lets one command take all of it.
type limitHost struct {
	*scriptHost
	seen       map[string]time.Duration
	advanceFor string
}

func (h *limitHost) Run(ctx context.Context, cmd HostCommand) (PlanOutput, error) {
	key := cmd.Path() + " " + strings.Join(cmd.Args(), " ")
	h.seen[key] = cmd.Limits().Timeout
	out, err := h.scriptHost.Run(ctx, cmd)
	if key == h.advanceFor || (h.advanceFor == "*" && key != "") {
		h.scriptHost.now = h.scriptHost.now.Add(cmd.Limits().Timeout)
	}
	return out, err
}

func (h *limitHost) Now() time.Time { return h.scriptHost.now }
