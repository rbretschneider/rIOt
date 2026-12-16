//go:build linux && aptfixture

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). Real apt, disposable container
// only (the same guard as the other fixtures).

// A real apt run holds the package locks while a maintainer script runs. The
// helper's own locks must see that as busy (R6) and take nothing, and must get
// all three as soon as apt has ended. The other direction, apt blocked by the
// helper, is TestApt_PD_AC061_OutsideAptBlockedDuringRun.
// Covers AC-061
func TestApt_PD_AC061_QA_LockHeldByARealAptIsBusyUntilItEnds(t *testing.T) {
	w := newPlanWorld(t, false)
	src := filepath.Join(w.debs, "qa-slow-src")
	if err := os.MkdirAll(filepath.Join(src, "DEBIAN"), 0o755); err != nil {
		t.Fatal(err)
	}
	control := "Package: qa-slow\nVersion: 1\nArchitecture: all\nMaintainer: rIOt fixture <fixture@example.invalid>\nDescription: disposable slow package\n"
	if err := os.WriteFile(filepath.Join(src, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "DEBIAN", "postinst"), []byte("#!/bin/sh\nsleep 14\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	deb := src + ".deb"
	w.run("dpkg-deb", "--build", "--root-owner-group", src, deb)
	t.Cleanup(func() { _, _ = w.try("dpkg", "--purge", "--force-all", "qa-slow") })

	apt := exec.Command("apt-get", "-y", "-o", "Acquire::Retries=0", "install", deb)
	apt.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	if err := apt.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- apt.Wait() }()

	short := maintenance.DefaultAptLockConfig()
	short.Wait, short.Poll = 600*time.Millisecond, 200*time.Millisecond
	busy := false
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		set, err := maintenance.AcquireAptLocks(context.Background(), short)
		if err == nil {
			_ = set.Close()
			continue
		}
		refusalOf(t, err, maintenance.PlanRefuseBusy)
		busy = true
		break
	}
	if !busy {
		t.Fatalf("[AC-061] the helper took its locks while a real apt was installing a package")
	}
	time.Sleep(2 * time.Second)
	if set, err := maintenance.AcquireAptLocks(context.Background(), short); err == nil {
		_ = set.Close()
		t.Errorf("[AC-061] the helper took its locks in the middle of a maintainer script of a real apt run")
	}
	if err := <-done; err != nil {
		t.Fatalf("apt-get failed: %v", err)
	}
	set, err := maintenance.AcquireAptLocks(context.Background(), short)
	if err != nil {
		t.Fatalf("[AC-061] the locks must be free after apt ended: %v", err)
	}
	_ = set.Close()
}
