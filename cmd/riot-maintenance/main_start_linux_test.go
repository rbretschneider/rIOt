//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// startRig runs the helper's start order against a disposable history directory
// with a fake clock, a fake runner and fake holds. Nothing starts a process.
type startRig struct {
	t      *testing.T
	dir    string
	store  *maintenance.Store
	runner *recordingRunner
	holds  *recordingHolds
	worker *maintenance.Worker
	seams  startSeams

	mu      sync.Mutex
	now     time.Time
	events  []string
	journal []string
	limit   maintenance.RunLimit
	next    int
	mode    string
	seeded  int
	tmpl    []maintenance.Record
}

type recordingRunner struct {
	calls []string
	// alternate makes the upgrade steps report a summary: every other one a
	// package upgraded, the rest none, so a series of runs falls in both history
	// classes.
	alternate bool
	upgrades  int
}

func (r *recordingRunner) Run(_ context.Context, path string, args ...string) (maintenance.CommandResult, error) {
	r.calls = append(r.calls, path+" "+strings.Join(args, " "))
	if r.alternate && len(args) > 0 && (args[len(args)-1] == "upgrade" || args[len(args)-1] == "dist-upgrade") {
		r.upgrades++
		if r.upgrades%2 == 0 {
			return maintenance.CommandResult{Output: "3 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"}, nil
		}
		return maintenance.CommandResult{Output: "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"}, nil
	}
	return maintenance.CommandResult{}, nil
}

type recordingHolds struct {
	log        func(string)
	restoreErr error
}

func (h *recordingHolds) Snapshot(context.Context) (maintenance.HoldSnapshot, error) {
	return maintenance.HoldSnapshot{Packages: []string{"linux-image-generic"}, Versions: map[string]string{"linux-image-generic": "1"}}, nil
}
func (h *recordingHolds) Release(context.Context, maintenance.HoldSnapshot) error { return nil }
func (h *recordingHolds) Restore(context.Context, maintenance.HoldSnapshot) error {
	h.log("holds:restore")
	return h.restoreErr
}
func (h *recordingHolds) Changes(context.Context, maintenance.HoldSnapshot) ([]maintenance.VersionChange, error) {
	return nil, nil
}

// rigDir returns a fresh history directory. It prefers a RAM-backed file system
// (/dev/shm) where one exists: a start makes about 30 synced writes, and on a slow
// disk (Docker Desktop's, for one) the tests took 642 s. The product code still
// syncs; only the disk under the test is different. Without /dev/shm the
// directory is t.TempDir().
func rigDir(t *testing.T) string {
	t.Helper()
	const tmpfsMagic = 0x01021994
	var st syscall.Statfs_t
	if err := syscall.Statfs("/dev/shm", &st); err == nil && st.Type == tmpfsMagic {
		if dir, err := os.MkdirTemp("/dev/shm", "riot-start-"); err == nil {
			t.Cleanup(func() { os.RemoveAll(dir) })
			return dir
		}
	}
	return t.TempDir()
}

func newStartRig(t *testing.T) *startRig {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("root-owned fixture history requires the disposable root Linux environment")
	}
	dir := rigDir(t)
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	store, err := maintenance.OpenStoreAt(dir, os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := &startRig{t: t, dir: dir, store: store, runner: &recordingRunner{}, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC),
		limit: maintenance.RunLimit{Value: maintenance.RunLimitDefault, Origin: maintenance.RunLimitFromDefault}, mode: "full"}
	g.holds = &recordingHolds{log: g.log}
	g.worker = &maintenance.Worker{Store: store, Runner: g.runner, Holds: g.holds, Now: g.clock}
	g.seams = startSeams{
		readLimit: func() maintenance.RunLimit { g.log("readLimit"); return g.limit },
		prerequisites: func(context.Context) error {
			g.log("prerequisites")
			return nil
		},
		readTerminal: func(string) (maintenance.Record, error) {
			g.log("readTerminal")
			return maintenance.Record{}, os.ErrNotExist
		},
		readInbox: func() (maintenance.Inbox, error) {
			g.log("readInbox")
			g.next++
			req := maintenance.Request{Version: 1, CommandID: fmt.Sprintf("3db2d182-61f4-4a4a-b515-2430%08x", g.next), Mode: g.mode}
			return maintenance.Inbox{Request: &req}, nil
		},
		now:     g.clock,
		journal: func(line string) { g.mu.Lock(); g.journal = append(g.journal, line); g.mu.Unlock() },
	}
	return g
}

func (g *startRig) clock() time.Time { g.mu.Lock(); defer g.mu.Unlock(); return g.now }
func (g *startRig) advance(d time.Duration) {
	g.mu.Lock()
	g.now = g.now.Add(d)
	g.mu.Unlock()
}
func (g *startRig) log(e string) { g.mu.Lock(); g.events = append(g.events, e); g.mu.Unlock() }
func (g *startRig) start() error { return start(context.Background(), g.store, g.worker, g.seams) }
func (g *startRig) record(id string) []byte {
	g.t.Helper()
	data, err := os.ReadFile(filepath.Join(g.dir, id+".json"))
	if err != nil {
		g.t.Fatal(err)
	}
	return data
}

// seedRuns puts n runs into the history, one minute apart, as if n starts had
// been made, and returns the clock value of the first one. It does not make n
// real starts, which would cost about 30 synced writes each and made these tests
// last minutes on a slow disk. Two real starts (one that reports nothing
// upgraded, one that reports packages upgraded) are made in a separate rig, and
// their archives are copied with new IDs and times. The product code, with all its
// syncs, is not touched, and the start under test still reads and rotates a
// directory of real archives. The clock ends where runsAtMinuteSpacing leaves it.
func (g *startRig) seedRuns(n int) time.Time {
	g.t.Helper()
	first := g.clock()
	g.seedRunsAt(first, n, time.Minute)
	g.advance(time.Duration(n) * time.Minute)
	return first
}

// seedRunsAt writes n archives that started at first, first+step, and so on.
func (g *startRig) seedRunsAt(first time.Time, n int, step time.Duration) {
	g.t.Helper()
	templates := g.templates()
	for i := 0; i < n; i++ {
		rec := templates[i%len(templates)]
		at := first.Add(time.Duration(i) * step)
		took := rec.UpdatedAt.Sub(rec.StartedAt)
		finished := at.Add(took)
		g.seeded++
		rec.CommandID = fmt.Sprintf("3db2d182-61f4-4a4a-b515-2431%08x", g.seeded)
		rec.StartedAt, rec.UpdatedAt, rec.FinishedAt = at, finished, &finished
		data, err := json.Marshal(rec)
		if err != nil {
			g.t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(g.dir, rec.CommandID+".json"), data, 0640); err != nil {
			g.t.Fatal(err)
		}
	}
}

// templates returns the archives of two real starts, made once per rig in a
// separate rig so that they are not part of this one's history.
func (g *startRig) templates() []maintenance.Record {
	g.t.Helper()
	if g.tmpl != nil {
		return g.tmpl
	}
	other := newStartRig(g.t)
	other.mode = g.mode
	other.runner.alternate = true
	for i := 0; i < 2; i++ {
		if err := other.start(); err != nil {
			g.t.Fatalf("template run %d: %v", i+1, err)
		}
		other.advance(time.Minute)
	}
	for i := 1; i <= 2; i++ {
		var rec maintenance.Record
		if err := json.Unmarshal(other.record(fmt.Sprintf("3db2d182-61f4-4a4a-b515-2430%08x", i)), &rec); err != nil {
			g.t.Fatal(err)
		}
		g.tmpl = append(g.tmpl, rec)
	}
	return g.tmpl
}

// runsAtMinuteSpacing starts n runs, one minute apart, and returns the clock
// value of the first one.
func (g *startRig) runsAtMinuteSpacing(n int) time.Time {
	g.t.Helper()
	first := g.clock()
	for i := 0; i < n; i++ {
		if err := g.start(); err != nil {
			g.t.Fatalf("run %d of %d was refused: %v", i+1, n, err)
		}
		g.advance(time.Minute)
	}
	return first
}

func TestRunLimit_PD_AC065_ThirteenthStartsNoCommand(t *testing.T) {
	for _, tc := range []struct {
		limit int
		mode  string
	}{{12, "full"}, {12, "security"}, {12, "repair"}, {6, "full"}, {24, "full"}} {
		limit, mode := tc.limit, tc.mode
		t.Run(fmt.Sprintf("[AC-065] limit %d, mode %s: the next start runs no command and writes no record", limit, mode), func(t *testing.T) {
			g := newStartRig(t)
			g.limit = maintenance.RunLimit{Value: limit, Origin: maintenance.RunLimitFromFile}
			g.mode = mode
			// Above 12 the history cannot hold that many recent records of one class
			// (AD-006), so half of the runs report a package upgraded and half none.
			g.runner.alternate = true
			first := g.seedRuns(limit)
			calls, entries := len(g.runner.calls), dirEntries(t, g.dir)
			err := g.start()
			if !errors.Is(err, maintenance.ErrRunLimit) {
				t.Fatalf("start number %d = %v; want the run limit", limit+1, err)
			}
			if len(g.runner.calls) != calls || dirEntries(t, g.dir) != entries {
				t.Errorf("a refused start ran %d commands and changed %d directory entries", len(g.runner.calls)-calls, dirEntries(t, g.dir)-entries)
			}
			if last := g.events[len(g.events)-1]; last != "readLimit" {
				t.Errorf("the refused start went on after the limit: last event %q", last)
			}
			// accepted once the oldest run is more than 60 minutes old
			g.now = first.Add(60*time.Minute + time.Second)
			if err = g.start(); err != nil {
				t.Fatalf("a start 60 minutes and a second after the oldest run was refused: %v", err)
			}
		})
	}
	t.Run("[AC-065] the run still refused one second before the oldest is 60 minutes old", func(t *testing.T) {
		g := newStartRig(t)
		first := g.seedRuns(12)
		g.now = first.Add(60*time.Minute - time.Second)
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("start = %v; want the run limit", err)
		}
	})
	t.Run("[AC-065] the refusal names the count, the window and the limit", func(t *testing.T) {
		g := newStartRig(t)
		g.seedRuns(12)
		err := g.start()
		if err == nil || !strings.Contains(err.Error(), "12 runs started in the last 60 minutes, the limit is 12") {
			t.Fatalf("error = %v", err)
		}
	})
}

func dirEntries(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestRunLimit_PD_AC079_HoldsPutBackFirst(t *testing.T) {
	unfinishedWithReleasedHolds := func(g *startRig) {
		g.t.Helper()
		g.seedRuns(12)
		rec := maintenance.Record{
			Version: 1, CommandID: "3db2d182-61f4-4a4a-b515-243000000099", Mode: "full", IncludeRebootClass: true,
			StartedAt: g.clock(), UpdatedAt: g.clock(), Phase: "hold_release", Outcome: "running", HoldsReleased: true,
			Holds: maintenance.HoldSnapshot{Packages: []string{"linux-image-generic"}, Versions: map[string]string{"linux-image-generic": "1"}},
		}
		if err := g.store.Save(rec); err != nil {
			g.t.Fatal(err)
		}
		g.events = nil
	}
	check := func(t *testing.T, g *startRig) {
		t.Helper()
		err := g.start()
		if err == nil || !strings.Contains(err.Error(), "fresh operator retry required") {
			t.Fatalf("start = %v; want the recovery refusal", err)
		}
		want := "prerequisites,readTerminal,holds:restore"
		if got := strings.Join(g.events, ","); got != want {
			t.Errorf("events = %s; want %s: the holds are put back and the setting and the limit are never reached", got, want)
		}
		cur, err := g.store.Current()
		if err != nil || !cur.Terminal() || cur.HoldsReleased || cur.Outcome != "interrupted" {
			t.Errorf("the dead run's record was not closed with its holds back: %+v %v", cur, err)
		}
	}
	t.Run("[AC-079] a reached run limit and an unfinished run with released holds: the holds are put back and the request is refused", func(t *testing.T) {
		g := newStartRig(t)
		unfinishedWithReleasedHolds(g)
		check(t, g)
		g.events = nil
		callsBefore := len(g.runner.calls)
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("the next start = %v; want the run limit, now that the holds are back", err)
		}
		if len(g.runner.calls) != callsBefore {
			t.Error("a command ran although the limit is reached")
		}
	})
	t.Run("[AC-079] the same with a damaged run-limit.json: the setting is not even read before the holds are back", func(t *testing.T) {
		g := newStartRig(t)
		g.limit = maintenance.RunLimit{Value: 6, Origin: maintenance.RunLimitFromFault, Fault: errors.New("broken")}
		g.runsAtMinuteSpacing(6)
		g.events, g.journal = nil, nil
		rec := maintenance.Record{
			Version: 1, CommandID: "3db2d182-61f4-4a4a-b515-243000000099", Mode: "full", IncludeRebootClass: true,
			StartedAt: g.clock(), UpdatedAt: g.clock(), Phase: "hold_release", Outcome: "running", HoldsReleased: true,
			Holds: maintenance.HoldSnapshot{Packages: []string{"linux-image-generic"}, Versions: map[string]string{"linux-image-generic": "1"}},
		}
		if err := g.store.Save(rec); err != nil {
			t.Fatal(err)
		}
		check(t, g)
		if len(g.journal) != 0 {
			t.Errorf("the recovery wrote journal lines about the setting: %q", g.journal)
		}
	})
	t.Run("[AC-079] a recovery that fails again and again adds no record and runs no package command", func(t *testing.T) {
		g := newStartRig(t)
		unfinishedWithReleasedHolds(g)
		g.holds.restoreErr = errors.New("apt-mark failed")
		callsBefore := len(g.runner.calls)
		err := g.start()
		if err == nil || !strings.Contains(err.Error(), "apt-mark failed") {
			t.Fatalf("start = %v; want the hold error reported", err)
		}
		// The first failed recovery closes the dead run's record. Later ones only
		// try the holds again and add no record.
		entriesAfterFirst := dirEntries(t, g.dir)
		for i := 1; i <= 3; i++ {
			if err = g.start(); err == nil || !strings.Contains(err.Error(), "apt-mark failed") {
				t.Fatalf("repeat %d: start = %v; want the hold error reported again", i, err)
			}
		}
		if len(g.runner.calls) != callsBefore {
			t.Error("the recovery ran a package command")
		}
		if got := dirEntries(t, g.dir); got != entriesAfterFirst {
			t.Errorf("repeated failed recoveries changed the directory: %d entries after the first, %d after the last", entriesAfterFirst, got)
		}
		cur, _ := g.store.Current()
		if !cur.HoldsReleased || !cur.HoldCleanupFailed {
			t.Errorf("the record must keep saying that the holds are out: %+v", cur)
		}
	})
}

func TestRunLimit_PD_AC081_StartOrderAndJournal(t *testing.T) {
	t.Run("[AC-081] the order is setting, run limit, prerequisites, request, then the run", func(t *testing.T) {
		g := newStartRig(t)
		if err := g.start(); err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Join(g.events, ","), "readLimit,prerequisites,readInbox"; got != want {
			t.Errorf("events = %s; want %s", got, want)
		}
		if len(g.runner.calls) == 0 {
			t.Error("the run did not start")
		}
	})
	t.Run("[AC-081] a reached limit stops before the prerequisites and before the request is read", func(t *testing.T) {
		g := newStartRig(t)
		g.seedRuns(12)
		g.events = nil
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatal(err)
		}
		if got := strings.Join(g.events, ","); got != "readLimit" {
			t.Errorf("events = %s; want only readLimit", got)
		}
	})
	t.Run("[AC-081] a fault: one journal line, the limit is 6, the sixth run starts and the seventh is refused", func(t *testing.T) {
		g := newStartRig(t)
		g.limit = maintenance.RunLimit{Value: 6, Origin: maintenance.RunLimitFromFault, Fault: errors.New("max_runs_per_hour 99 is outside 6 to 24")}
		g.runsAtMinuteSpacing(6)
		if len(g.journal) != 6 {
			t.Errorf("%d journal lines for 6 starts with a faulty setting, want one per start: %q", len(g.journal), g.journal)
		}
		for _, line := range g.journal {
			if !strings.Contains(line, "/etc/riot-maintenance/run-limit.json") || !strings.Contains(line, "outside 6 to 24") || !strings.Contains(line, "6 runs per hour apply") {
				t.Errorf("journal line %q lacks the path, the reason or the value", line)
			}
		}
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("the seventh start = %v; want the run limit", err)
		}
	})
	t.Run("[AC-081] a missing file means 12 and writes no journal line", func(t *testing.T) {
		g := newStartRig(t)
		g.runsAtMinuteSpacing(12)
		if len(g.journal) != 0 {
			t.Errorf("journal lines for a missing setting: %q", g.journal)
		}
	})
	t.Run("[AC-081] a valid file writes no journal line", func(t *testing.T) {
		g := newStartRig(t)
		g.limit = maintenance.RunLimit{Value: 9, Origin: maintenance.RunLimitFromFile}
		g.runsAtMinuteSpacing(9)
		if len(g.journal) != 0 {
			t.Errorf("journal lines for a valid setting: %q", g.journal)
		}
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("the tenth start = %v; want the run limit of 9", err)
		}
	})
	t.Run("[AC-081] a fault never reaches the run output or the record: the bytes equal those of a host without a fault", func(t *testing.T) {
		clean := newStartRig(t)
		faulty := newStartRig(t)
		faulty.limit = maintenance.RunLimit{Value: 6, Origin: maintenance.RunLimitFromFault, Fault: errors.New("broken")}
		for _, g := range []*startRig{clean, faulty} {
			if err := g.start(); err != nil {
				t.Fatal(err)
			}
		}
		id := "3db2d182-61f4-4a4a-b515-243000000001"
		if a, b := clean.record(id), faulty.record(id); string(a) != string(b) {
			t.Errorf("record bytes differ with a faulty setting\nclean:  %s\nfaulty: %s", a, b)
		}
		var rec maintenance.Record
		if err := json.Unmarshal(faulty.record(id), &rec); err != nil || strings.Contains(rec.Output+rec.Summary, "run-limit") {
			t.Errorf("the fault leaked into the record: %v", err)
		}
	})
	t.Run("[AC-081] an unreadable value from the reader never means no limit", func(t *testing.T) {
		g := newStartRig(t)
		g.limit = maintenance.RunLimit{Origin: maintenance.RunLimitUnreadable, Fault: os.ErrPermission}
		g.runsAtMinuteSpacing(6)
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("the seventh start = %v; want the run limit of 6", err)
		}
	})
}

func TestStart_PD_AC079_PrerequisiteFailureStopsBeforeTheRequest(t *testing.T) {
	g := newStartRig(t)
	g.seams.prerequisites = func(context.Context) error { g.log("prerequisites"); return maintenance.ErrUnsupported }
	err := g.start()
	if !errors.Is(err, maintenance.ErrUnsupported) {
		t.Fatalf("start = %v; want the prerequisite error", err)
	}
	if got := strings.Join(g.events, ","); got != "readLimit,prerequisites" {
		t.Errorf("events = %s; want the request never read", got)
	}
	if len(g.runner.calls) != 0 {
		t.Error("a command ran although the prerequisites failed")
	}
}
