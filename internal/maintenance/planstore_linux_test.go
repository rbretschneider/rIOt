//go:build linux

package maintenance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// planDirs makes the two history directories the way install.sh does: root:gid
// 0750. It needs root, like the other store tests.
func planDirs(t *testing.T) (oldDir, newDir string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("root-owned fixture history requires the disposable root Linux environment")
	}
	base := t.TempDir()
	oldDir, newDir = filepath.Join(base, "old"), filepath.Join(base, "new")
	for _, d := range []string{oldDir, newDir} {
		if err := os.Mkdir(d, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, 0750); err != nil {
			t.Fatal(err)
		}
	}
	return oldDir, newDir
}

func openPlan(t *testing.T, oldDir, newDir string) *PlanStore {
	t.Helper()
	s, err := OpenPlanStoreAt(newDir, os.Getegid(), existingDirHas(oldDir))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	s.journal = func(l string) error { lines = append(lines, l); return nil }
	t.Cleanup(func() { s.Close() })
	return s
}

func newCheckRecord(start time.Time) PlanRecord {
	return PlanRecord{Version: PlanVersionCheck, CommandID: uuid.NewString(), Mode: PlanModeCheck, StartedAt: start, UpdatedAt: start, Phase: planPhaseAccepted, Outcome: "running"}
}

func finishedCheck(rec PlanRecord, result string) PlanRecord {
	end := rec.StartedAt.Add(time.Second)
	rec.UpdatedAt, rec.FinishedAt, rec.Phase = end, &end, planPhaseFinished
	rec.Outcome, rec.Result = "success", PlanResultRefreshed
	if result == PlanResultRefused {
		rec.Outcome, rec.Result, rec.Refusal, rec.ExitCode = "error", PlanResultRefused, "refused_check_too_soon", 1
	}
	return rec
}

func TestPlanStore_PD_AC038_RunningThenArchive(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	rec := newCheckRecord(planClock)
	if err := s.Begin(rec); err != nil {
		t.Fatalf("[AC-038] %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "running.json")); err != nil {
		t.Fatalf("[AC-038] running.json must exist while the run is open: %v", err)
	}
	got, err := ReadPlanRunning2(newDir)
	if err != nil || !got.Present || !got.Parsed || got.Record.CommandID != rec.CommandID {
		t.Fatalf("[AC-038] the agent must see the open run: %+v, %v", got, err)
	}
	done := finishedCheck(rec, PlanResultRefreshed)
	if err := s.Finish(done); err != nil {
		t.Fatalf("[AC-038] %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "running.json")); !os.IsNotExist(err) {
		t.Errorf("[AC-038] running.json must be gone after Finish: %v", err)
	}
	back, err := readPlanTerminalAt(newDir, rec.CommandID)
	if err != nil || back.Result != PlanResultRefreshed {
		t.Errorf("[AC-038] the agent must read the archive: %+v, %v", back, err)
	}
	entries, _ := os.ReadDir(oldDir)
	if len(entries) != 0 {
		t.Errorf("[AC-053] nothing may be written to the existing directory, found %d entries", len(entries))
	}
}

func ReadPlanRunning2(dir string) (PlanRunning, error) { return readPlanRunningAt(dir) }

func TestPlanStore_PD_AC053_DuplicateInEitherDirectoryRefuses(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	rec := newCheckRecord(planClock)
	if err := s.Begin(rec); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(finishedCheck(rec, PlanResultRefreshed)); err != nil {
		t.Fatal(err)
	}
	again := newCheckRecord(planClock.Add(time.Hour))
	again.CommandID = rec.CommandID
	if err := s.Begin(again); err == nil {
		t.Error("[AC-053] an ID with an archive in the new directory must be refused")
	}
	// An ID with a record in the existing directory.
	old, err := OpenStoreAt(oldDir, os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	r1 := Record{Version: 1, CommandID: uuid.NewString(), Mode: "full", StartedAt: planClock, UpdatedAt: planClock, Phase: "accepted", Outcome: "running"}
	if err := old.Begin(r1); err != nil {
		t.Fatalf("setup: %v", err)
	}
	dup := newCheckRecord(planClock.Add(time.Hour))
	dup.CommandID = r1.CommandID
	if err := s.Begin(dup); err == nil || !strings.Contains(err.Error(), "existing history") {
		t.Errorf("[AC-053] an ID that current.json of the existing directory holds must be refused, got %v", err)
	}
}

func TestPlanStore_PD_AC078_AnUnfinishedRunIsArchivedAsInterrupted(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	first := newCheckRecord(planClock)
	if err := s.Begin(first); err != nil {
		t.Fatal(err)
	}
	second := newCheckRecord(planClock.Add(time.Hour))
	if err := s.Begin(second); err != nil {
		t.Fatalf("[AC-078] %v", err)
	}
	rec, err := readPlanTerminalAt(newDir, first.CommandID)
	if err != nil || rec.Outcome != "interrupted" || rec.Validate() != nil {
		t.Fatalf("[AC-078] the dead run must be archived as interrupted: %+v, %v", rec, err)
	}
	starts, err := s.CheckStarts()
	if err != nil || len(starts) != 2 {
		t.Errorf("[AC-039] the interrupted check and the open one both count for the 10-minute rule: %v, %v", starts, err)
	}
}

func TestPlanStore_PD_AC078_RunningLeftBesideItsArchiveIsRemoved(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	rec := newCheckRecord(planClock)
	if err := s.Begin(rec); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(newDir, "running.json"))
	if err := s.Finish(finishedCheck(rec, PlanResultRefreshed)); err != nil {
		t.Fatal(err)
	}
	// A crash between the archive and the removal leaves both.
	if err := os.WriteFile(filepath.Join(newDir, "running.json"), data, 0640); err != nil {
		t.Fatal(err)
	}
	if err := s.Begin(newCheckRecord(planClock.Add(time.Hour))); err != nil {
		t.Fatalf("[AC-078] %v", err)
	}
	if _, err := os.Stat(filepath.Join(newDir, rec.CommandID+".json")); err != nil {
		t.Error("[AC-078] the finished archive must stay")
	}
	got, _ := readPlanRunningAt(newDir)
	if got.Record.CommandID == rec.CommandID {
		t.Error("[AC-078] the stale running.json must be replaced")
	}
}

func TestPlanStore_PD_AC078_ADamagedEntryRefusesTheNewActionAndNamesTheFile(t *testing.T) {
	for name, content := range map[string]string{
		"running.json":                     "{not json",
		uuid.NewString() + ".json":         `{"version":3}`,
		"unknown.txt":                      "x",
		"3db2d182-61f4-4a4a-b515-2430aaaa": "x",
	} {
		t.Run(name, func(t *testing.T) {
			oldDir, newDir := planDirs(t)
			if err := os.WriteFile(filepath.Join(newDir, name), []byte(content), 0640); err != nil {
				t.Fatal(err)
			}
			s := openPlan(t, oldDir, newDir)
			var lines []string
			s.journal = func(l string) error { lines = append(lines, l); return nil }
			err := s.Begin(newCheckRecord(planClock))
			if err == nil {
				t.Fatal("[AC-078] a damaged entry must refuse the new action")
			}
			if !strings.Contains(err.Error(), name[:min(len(name), 20)]) && !strings.Contains(strings.Join(lines, "\n"), name[:min(len(name), 20)]) {
				t.Errorf("[AC-078] the file name must be named, got %v / %v", err, lines)
			}
			if _, serr := s.CheckStarts(); serr == nil {
				t.Error("[AC-078] reading the starts must refuse as well")
			}
		})
	}
}

func TestPlanStore_PD_AC078_DamageNeverStopsExistingModes(t *testing.T) {
	oldDir, newDir := planDirs(t)
	old, err := OpenStoreAt(oldDir, os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	// Every kind of damage in the new directory.
	for name, content := range map[string]string{"running.json": "{broken", "junk.bin": "\x00\x01", uuid.NewString() + ".json": "[]"} {
		if err := os.WriteFile(filepath.Join(newDir, name), []byte(content), 0640); err != nil {
			t.Fatal(err)
		}
	}
	rec := Record{Version: 1, CommandID: uuid.NewString(), Mode: "full", StartedAt: planClock, UpdatedAt: planClock, Phase: "accepted", Outcome: "running"}
	if err := old.Begin(rec); err != nil {
		t.Fatalf("[AC-078] a damaged new directory stopped full: %v", err)
	}
	if err := old.CheckRunLimitPlus(planClock, 12, planRunStartsAt(newDir)); err != nil {
		t.Errorf("[AC-078] the run limit must still pass with damage in the new directory: %v", err)
	}
	// The damaged entries have recent file times, so each counts as one run; with
	// a limit of 3 they (plus nothing else) bring the count to the limit.
	if got := len(planRunStartsAt(newDir)); got != 3 {
		t.Errorf("[AC-078] 3 damaged entries count as 3 runs, got %d", got)
	}
	if err := old.CheckRunLimitPlus(time.Now(), 4, planRunStartsAt(newDir)); err != nil {
		// the old record is from the fixed clock, so it is not recent: 3 < 4
		t.Errorf("[AC-078] 3 recent damaged entries stay below a limit of 4: %v", err)
	}
	if err := old.CheckRunLimitPlus(time.Now(), 3, planRunStartsAt(newDir)); err == nil {
		t.Error("[AC-065] 3 recent damaged entries must reach a limit of 3")
	}
	// Missing directory, wrong rights, link: nothing is added and nothing fails.
	if got := planRunStartsAt(filepath.Join(newDir, "missing")); len(got) != 0 {
		t.Errorf("[AC-078] a missing directory adds nothing, got %d", len(got))
	}
	// Old damaged entries are older than the window and count as none.
	past := time.Now().Add(-3 * time.Hour)
	for _, name := range []string{"running.json", "junk.bin"} {
		_ = os.Chtimes(filepath.Join(newDir, name), past, past)
	}
	if got := CountRuns(planRunStartsAt(newDir), time.Now()); got != 1 {
		t.Errorf("[AC-078] only the entry with a recent file time counts, got %d", got)
	}
}

func TestPlanStore_PD_AC078_WrongRightsAndLinkAreRefused(t *testing.T) {
	oldDir, newDir := planDirs(t)
	if err := os.Chmod(newDir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPlanStoreAt(newDir, os.Getegid(), nil); err == nil {
		t.Error("[AC-078] a directory that is not 0750 must be refused")
	}
	if err := os.Chmod(newDir, 0750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(filepath.Dir(newDir), "link")
	if err := os.Symlink(newDir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPlanStoreAt(link, os.Getegid(), nil); err == nil {
		t.Error("[AC-078] a symbolic link must be refused")
	}
	_ = oldDir
}

func TestPlanStore_PD_AC081_RotationBoundsTheDirectory(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	now := planClock
	for i := 0; i < 40; i++ {
		rec := newCheckRecord(now.Add(time.Duration(i) * time.Hour))
		if err := s.Begin(rec); err != nil {
			t.Fatalf("[AC-081] run %d: %v", i, err)
		}
		if err := s.Finish(finishedCheck(rec, PlanResultRefreshed)); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(newDir)
	if len(entries) > PlanHistoryRecordsAfterRun || len(entries) > PlanHistoryQuietRecords+1 {
		t.Errorf("[AC-081] %d entries remain, a quiet history keeps %d (plus the run's own)", len(entries), PlanHistoryQuietRecords)
	}
	var total int64
	for _, e := range entries {
		info, _ := e.Info()
		total += info.Size()
	}
	if total > PlanHistoryBytesAfterRun {
		t.Errorf("[AC-081] %d bytes remain, limit %d", total, PlanHistoryBytesAfterRun)
	}
}

func TestPlanStore_PD_AC081_ARemovedRecordLeavesAJournalLine(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	var lines []string
	s.journal = func(l string) error { lines = append(lines, l); return nil }
	for i := 0; i < PlanHistoryQuietRecords+3; i++ {
		rec := newCheckRecord(planClock.Add(time.Duration(i) * time.Hour))
		if err := s.Begin(rec); err != nil {
			t.Fatal(err)
		}
		if err := s.Finish(finishedCheck(rec, PlanResultRefreshed)); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "history removed id=") && strings.Contains(l, "sha256=") {
			n++
		}
	}
	if n == 0 {
		t.Errorf("[AC-081] removals must be journaled with a hash, journal: %v", lines)
	}
	failing := openPlan(t, oldDir, newDir)
	failing.journal = func(string) error { return fmt.Errorf("journal full") }
	before, _ := os.ReadDir(newDir)
	if err := failing.Begin(newCheckRecord(planClock.Add(100 * time.Hour))); err == nil {
		t.Error("[AC-081] when the removal cannot be journaled the run must refuse")
	}
	after, _ := os.ReadDir(newDir)
	if len(after) != len(before) {
		t.Errorf("[AC-081] nothing may be removed without a journal line: %d -> %d", len(before), len(after))
	}
}

func TestPlanRunStarts_PD_AC065_NeverFailsAndIsBounded(t *testing.T) {
	oldDir, newDir := planDirs(t)
	_ = oldDir
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(newDir, fmt.Sprintf("junk-%03d", i)), []byte("x"), 0640); err != nil {
			t.Fatal(err)
		}
	}
	got := planRunStartsAt(newDir)
	if len(got) > maxHistoryEntries {
		t.Errorf("[AC-065] at most %d names are read, got %d", maxHistoryEntries, len(got))
	}
}

func TestPlanStore_PD_AC039_RefusedChecksDoNotCountForTheTenMinuteRule(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	rec := newCheckRecord(planClock)
	if err := s.Begin(rec); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(finishedCheck(rec, PlanResultRefused)); err != nil {
		t.Fatal(err)
	}
	starts, err := s.CheckStarts()
	if err != nil || len(starts) != 0 {
		t.Errorf("[AC-039] a refused check is not a check: %v, %v", starts, err)
	}
	if got := CountRuns(planRunStartsAt(newDir), planClock); got != 1 {
		t.Errorf("[AC-065] a refused run still counts towards the run limit, got %d", got)
	}
}

func TestPlanStore_PD_AC055_ManyChecksNeverTakeRoomFromPatchRecords(t *testing.T) {
	oldDir, newDir := planDirs(t)
	s := openPlan(t, oldDir, newDir)
	old, err := OpenStoreAt(oldDir, os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	// Fill the old history to its own rotation limit with patch records first.
	for i := 0; i < 5; i++ {
		start := planClock.Add(time.Duration(i) * time.Minute)
		rec := Record{Version: 1, CommandID: uuid.NewString(), Mode: "full", StartedAt: start, UpdatedAt: start, Phase: "accepted", Outcome: "running"}
		if err := old.Begin(rec); err != nil {
			t.Fatalf("[AC-055] patch record %d: %v", i, err)
		}
		end := start.Add(time.Second)
		rec.UpdatedAt, rec.FinishedAt, rec.Phase, rec.Outcome = end, &end, "finished", "success"
		if err := old.Finish(rec); err != nil {
			t.Fatalf("[AC-055] finishing patch record %d: %v", i, err)
		}
	}
	before, _ := os.ReadDir(oldDir)
	for i := 0; i < 35; i++ {
		rec := newCheckRecord(planClock.Add(time.Duration(i) * time.Hour))
		if err := s.Begin(rec); err != nil {
			t.Fatalf("[AC-055] check %d: %v", i, err)
		}
		if err := s.Finish(finishedCheck(rec, PlanResultRefreshed)); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := os.ReadDir(oldDir)
	if len(after) != len(before) {
		t.Errorf("[AC-055] checks changed the old history: %d entries before, %d after", len(before), len(after))
	}
	next := Record{Version: 1, CommandID: uuid.NewString(), Mode: "full", StartedAt: planClock.Add(time.Hour), UpdatedAt: planClock.Add(time.Hour), Phase: "accepted", Outcome: "running"}
	if err := old.Begin(next); err != nil {
		t.Errorf("[AC-055] Patch everything was refused after 35 checks: %v", err)
	}
}
