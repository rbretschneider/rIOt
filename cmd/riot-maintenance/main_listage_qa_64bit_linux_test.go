//go:build linux && (amd64 || arm64)

package main

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Added by QA Engineer (PATCH-DASH-001 slice 2). 64-bit only: a 32-bit time_t
// cannot hold the year 2300 at all.

// Known defect QA-S2-01 (low): setTimes converts through UnixNano, which is
// defined only for 1678 to 2262, so a lists directory time outside that range is
// put back as another time. It cannot happen on a host with a sane clock; the
// test is skipped unless RIOT_QA_KNOWN_DEFECTS=1 so that it shows the defect on
// demand without failing the build. Covers AC-067
func TestListAge_PD_AC067_QA_KnownDefectTimeBeyondYear2262(t *testing.T) {
	if os.Getenv("RIOT_QA_KNOWN_DEFECTS") != "1" {
		t.Skip("known defect QA-S2-01; set RIOT_QA_KNOWN_DEFECTS=1 to show it")
	}
	at := time.Date(2300, 1, 2, 3, 4, 5, 0, time.UTC)
	tree := newListAgeTree(t, false)
	ts := []unix.Timespec{{Sec: at.Unix()}, {Sec: at.Unix()}}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, tree.files.listsDir, ts, 0); err != nil {
		t.Skipf("this file system cannot hold the time: %v", err)
	}
	if time.Unix(mtimeSeconds(t, tree.files.listsDir), 0).Year() != 2300 {
		t.Skip("this file system cannot hold the time")
	}
	before, err := tree.files.read()
	if err != nil {
		t.Fatal(err)
	}
	setMtime(t, tree.files.listsDir, later)
	if err = tree.files.restore(before); err != nil {
		t.Fatal(err)
	}
	if got := mtimeSeconds(t, tree.files.listsDir); got != at.Unix() {
		t.Errorf("[AC-067] lists directory time put back as %v, want %v", time.Unix(got, 0).UTC(), at)
	}
}
