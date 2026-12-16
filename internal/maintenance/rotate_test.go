package maintenance

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var rotateNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func finishedRecord(mode, output string) Record {
	finished := rotateNow
	return Record{
		Version: 1, CommandID: "3db2d182-61f4-4a4a-b515-243000a43d34", Mode: mode,
		StartedAt: rotateNow, UpdatedAt: rotateNow, FinishedAt: &finished,
		Phase: "finished", Outcome: "success", Output: output,
	}
}

const quietSteps = "\n[configure]\n\n[audit]\n\n[check]\nReading package lists...\n\n[refresh]\nHit:1 http://deb.example/ stable InRelease\n\n[upgrade]\nReading package lists...\nCalculating upgrade...\n0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n\n[audit]\n\n[check]\nReading package lists...\n"

func TestRotate_PD_AC066_ClassifyRecords(t *testing.T) {
	cases := []struct {
		name string
		rec  func() Record
		want HistoryClass
	}{
		{"a full run that upgraded nothing", func() Record { return finishedRecord("full", quietSteps) }, ClassQuiet},
		{"a security run that upgraded nothing", func() Record { return finishedRecord("security", quietSteps) }, ClassQuiet},
		{"a full run that upgraded a package", func() Record {
			return finishedRecord("full", strings.Replace(quietSteps, "0 upgraded, 0 newly installed", "1 upgraded, 0 newly installed", 1))
		}, ClassPatch},
		{"a full run that installed a new package", func() Record {
			return finishedRecord("full", strings.Replace(quietSteps, "0 upgraded, 0 newly installed", "0 upgraded, 2 newly installed", 1))
		}, ClassPatch},
		{"an upgrade section with no summary line", func() Record {
			return finishedRecord("full", "\n[configure]\n\n[refresh]\n\n[upgrade]\nE: Unable to correct problems")
		}, ClassPatch},
		{"a full run whose refresh failed and did nothing else", func() Record {
			r := finishedRecord("full", "\n[configure]\n\n[audit]\n\n[check]\n\n[refresh]\nE: Failed to fetch")
			r.Outcome, r.ExitCode, r.Summary = "error", 100, "refresh failed: E: Failed to fetch"
			return r
		}, ClassQuiet},
		{"a repair that found nothing", func() Record {
			return finishedRecord("repair", "\n[configure]\n\n[audit]\n\n[check]\nReading package lists...\n")
		}, ClassQuiet},
		{"a repair with a repair section", func() Record {
			return finishedRecord("repair", "\n[configure]\n\n[audit]\nE: broken\n\n[repair]\nReading package lists...\n\n[configure]\n\n[audit]\n\n[check]\n")
		}, ClassPatch},
		{"a repair with text in the configure section", func() Record {
			return finishedRecord("repair", "\n[configure]\nSetting up foo (1.0) ...\n\n[audit]\n\n[check]\n")
		}, ClassPatch},
		{"a full run with text in the configure section", func() Record {
			return finishedRecord("full", strings.Replace(quietSteps, "[configure]\n", "[configure]\nSetting up foo (1.0) ...\n", 1))
		}, ClassPatch},
		{"an interrupted run", func() Record {
			r := finishedRecord("full", quietSteps)
			r.Outcome, r.Interrupted = "interrupted", true
			return r
		}, ClassPatch},
		{"an interrupted flag on a record that says success", func() Record {
			r := finishedRecord("repair", "\n[configure]\n\n[audit]\n\n[check]\n")
			r.Interrupted = true
			return r
		}, ClassPatch},
		{"a run with cut output", func() Record {
			r := finishedRecord("full", quietSteps)
			r.OutputTruncated = true
			return r
		}, ClassPatch},
		{"a run that released holds", func() Record {
			r := finishedRecord("full", quietSteps)
			r.HoldsReleased = true
			r.Outcome = "error"
			r.ExitCode = 1
			return r
		}, ClassPatch},
		{"a run with changed package versions", func() Record {
			r := finishedRecord("full", quietSteps)
			r.VersionChanges = []VersionChange{{Package: "linux-image-generic", Before: "1", After: "2"}}
			return r
		}, ClassPatch},
		{"a run that is not finished", func() Record {
			r := finishedRecord("full", quietSteps)
			r.FinishedAt, r.Outcome = nil, "running"
			return r
		}, ClassPatch},
		{"a version 2 run whose updater was skipped", func() Record {
			r := finishedRecord("full", quietSteps)
			r.Version, r.AptOutcome = 2, "success"
			r.RequestedExtraUpdaters = []string{"dietpi"}
			r.ExtraUpdaters = []UpdaterResult{{ID: "dietpi", Outcome: UpdaterSkipped, Reason: SkipNothingPending}}
			return r
		}, ClassQuiet},
		{"a version 2 run whose updater succeeded", func() Record {
			r := finishedRecord("full", quietSteps)
			r.Version, r.AptOutcome = 2, "success"
			r.RequestedExtraUpdaters = []string{"dietpi"}
			r.ExtraUpdaters = []UpdaterResult{{ID: "dietpi", Outcome: UpdaterSuccess}}
			return r
		}, ClassPatch},
		{"a version 2 run whose updater failed", func() Record {
			r := finishedRecord("full", quietSteps)
			r.Version, r.AptOutcome, r.Outcome, r.ExitCode = 2, "success", "error", 1
			r.RequestedExtraUpdaters = []string{"dietpi"}
			r.ExtraUpdaters = []UpdaterResult{{ID: "dietpi", Outcome: UpdaterFailed}}
			return r
		}, ClassPatch},
		{"a version 2 run whose apt part was interrupted", func() Record {
			r := finishedRecord("full", quietSteps)
			r.Version, r.AptOutcome, r.Outcome, r.ExitCode = 2, "interrupted", "interrupted", 1
			r.RequestedExtraUpdaters = []string{"dietpi"}
			return r
		}, ClassPatch},
	}
	for _, tc := range cases {
		t.Run("[AC-066] "+tc.name+" is class "+tc.want.String(), func(t *testing.T) {
			if got := ClassifyRecord(tc.rec()); got != tc.want {
				t.Errorf("ClassifyRecord = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRotate_PD_AC066_WorkingRepairIsClassP(t *testing.T) {
	t.Run("[AC-066] a repair that configured or installed anything is never quiet", func(t *testing.T) {
		for name, output := range map[string]string{
			"configure printed text": "\n[configure]\nSetting up libfoo ...\n\n[audit]\n\n[check]\n",
			"fix-broken ran":         "\n[configure]\n\n[audit]\ndpkg: error\n\n[repair]\n0 upgraded, 1 newly installed\n\n[configure]\n\n[audit]\n\n[check]\n",
			"repair header only":     "\n[configure]\n\n[repair]\n",
		} {
			if got := ClassifyRecord(finishedRecord("repair", output)); got != ClassPatch {
				t.Errorf("%s: class %s, want patch", name, got)
			}
		}
	})
	t.Run("[AC-066] a repair that found nothing is quiet", func(t *testing.T) {
		if got := ClassifyRecord(finishedRecord("repair", "\n[configure]\n\n[audit]\n\n[check]\nReading package lists...\n")); got != ClassQuiet {
			t.Errorf("class %s, want quiet", got)
		}
	})
}

func histRecord(id int, class HistoryClass, started time.Duration, size int64) HistoryRecord {
	at := rotateNow.Add(-started)
	return HistoryRecord{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", id), StartedAt: at, UpdatedAt: at, Size: size, Class: class}
}

func ids(h []HistoryRecord) []int {
	var out []int
	for _, r := range h {
		var n int
		fmt.Sscanf(r.ID, "00000000-0000-4000-8000-%012d", &n)
		out = append(out, n)
	}
	return out
}

func TestRotate_PD_AC066_PlanOrderAndPins(t *testing.T) {
	limits := ExistingHistoryLimits()
	t.Run("[AC-066] the oldest started_at goes first, then the command ID", func(t *testing.T) {
		h := []HistoryRecord{
			histRecord(1, ClassQuiet, 5*time.Hour, 1000), histRecord(2, ClassQuiet, 9*time.Hour, 1000), histRecord(3, ClassQuiet, 9*time.Hour, 1000),
		}
		limits := RotationLimits{PatchRecords: 15, PatchBytes: 1 << 30, QuietRecords: 1, QuietBytes: 1 << 30}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil || fmt.Sprint(ids(got)) != "[2 3]" {
			t.Fatalf("victims %v, err %v; want [2 3]", ids(got), err)
		}
	})
	t.Run("[AC-066] records dated in the future go before the oldest", func(t *testing.T) {
		future := histRecord(9, ClassQuiet, -3*time.Hour, 1000)
		h := []HistoryRecord{histRecord(1, ClassQuiet, 9*time.Hour, 1000), future, histRecord(2, ClassQuiet, 8*time.Hour, 1000)}
		limits := RotationLimits{PatchRecords: 15, PatchBytes: 1 << 30, QuietRecords: 2, QuietBytes: 1 << 30}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil || fmt.Sprint(ids(got)) != "[9]" {
			t.Fatalf("victims %v, err %v; want [9]", ids(got), err)
		}
	})
	t.Run("[AC-066] the archive of the command in current.json is never chosen", func(t *testing.T) {
		pinned := histRecord(1, ClassQuiet, 20*time.Hour, 1000)
		pinned.Pinned = true
		h := []HistoryRecord{pinned, histRecord(2, ClassQuiet, 5*time.Hour, 1000)}
		limits := RotationLimits{PatchRecords: 15, PatchBytes: 1 << 30, QuietRecords: 1, QuietBytes: 1 << 30}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil || fmt.Sprint(ids(got)) != "[2]" {
			t.Fatalf("victims %v, err %v; want [2]", ids(got), err)
		}
	})
	t.Run("[AC-066] a record updated 59 minutes ago is protected, one updated 60 minutes ago is not", func(t *testing.T) {
		recent := histRecord(1, ClassQuiet, 70*time.Minute, 1000)
		recent.UpdatedAt = rotateNow.Add(-59 * time.Minute)
		boundary := histRecord(2, ClassQuiet, 80*time.Minute, 1000)
		boundary.UpdatedAt = rotateNow.Add(-60 * time.Minute)
		limits := RotationLimits{PatchRecords: 15, PatchBytes: 1 << 30, QuietRecords: 1, QuietBytes: 1 << 30}
		got, err := PlanRotation([]HistoryRecord{recent, boundary}, limits, rotateNow, false)
		if err != nil || fmt.Sprint(ids(got)) != "[2]" {
			t.Fatalf("victims %v, err %v; want [2]", ids(got), err)
		}
	})
	t.Run("[AC-066] the byte limit alone can choose a record", func(t *testing.T) {
		h := []HistoryRecord{histRecord(1, ClassPatch, 9*time.Hour, 4<<20), histRecord(2, ClassPatch, 8*time.Hour, 3<<20)}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil || fmt.Sprint(ids(got)) != "[1]" {
			t.Fatalf("victims %v, err %v; want [1]", ids(got), err)
		}
	})
	t.Run("[AC-066] Check now (quietOnly) never touches class patch", func(t *testing.T) {
		var h []HistoryRecord
		for i := 0; i < 20; i++ {
			h = append(h, histRecord(i, ClassPatch, time.Duration(10+i)*time.Hour, 1000))
		}
		h = append(h, histRecord(100, ClassQuiet, 30*time.Hour, 1000))
		got, err := PlanRotation(h, limits, rotateNow, true)
		if err != nil || len(got) != 0 {
			t.Fatalf("victims %v, err %v; want none", ids(got), err)
		}
	})
	t.Run("[AC-066] nothing over the limits chooses nothing", func(t *testing.T) {
		var h []HistoryRecord
		for i := 0; i < 15; i++ {
			h = append(h, histRecord(i, ClassPatch, time.Duration(10+i)*time.Hour, 1000))
		}
		for i := 0; i < 12; i++ {
			h = append(h, histRecord(100+i, ClassQuiet, time.Duration(10+i)*time.Hour, 1000))
		}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil || len(got) != 0 {
			t.Fatalf("victims %v, err %v", ids(got), err)
		}
	})
}

func TestRotate_PD_AC066_QuietRunsEvictOnlyOnePatchRecord(t *testing.T) {
	limits := ExistingHistoryLimits()
	var h []HistoryRecord
	for i := 0; i < 16; i++ {
		h = append(h, histRecord(i, ClassPatch, time.Duration(100+i)*time.Hour, 50<<10))
	}
	removedPatch := 0
	for run := 0; run < 40; run++ {
		victims, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		gone := map[string]bool{}
		for _, v := range victims {
			gone[v.ID] = true
			if v.Class == ClassPatch {
				removedPatch++
			}
		}
		var kept []HistoryRecord
		for _, r := range h {
			if !gone[r.ID] {
				kept = append(kept, r)
			}
		}
		// the quiet run adds its own record, long enough ago to be deletable later
		kept = append(kept, histRecord(1000+run, ClassQuiet, time.Duration(10+run)*time.Hour, 50<<10))
		h = kept
	}
	if removedPatch != 1 {
		t.Errorf("40 quiet runs removed %d patch records, want exactly 1", removedPatch)
	}
	patch, quiet := 0, 0
	for _, r := range h {
		if r.Class == ClassPatch {
			patch++
		} else {
			quiet++
		}
	}
	if patch != HistoryPatchRecords || quiet > HistoryQuietRecords+1 {
		t.Errorf("after 40 quiet runs: %d patch and %d quiet records, want %d and at most %d", patch, quiet, HistoryPatchRecords, HistoryQuietRecords+1)
	}
}

func TestRotate_PD_AC081_PlanLimitAboveTwelveRefusesInsteadOfDeletingRecent(t *testing.T) {
	limits := ExistingHistoryLimits()
	recentOf := func(class HistoryClass, n int) []HistoryRecord {
		var h []HistoryRecord
		for i := 0; i < n; i++ {
			h = append(h, histRecord(i+int(class)*500, class, time.Duration(5+i)*time.Minute, 1000))
		}
		return h
	}
	t.Run("[AC-081] 16 recent patch records cannot be brought to 15: refused, nothing chosen", func(t *testing.T) {
		got, err := PlanRotation(recentOf(ClassPatch, 16), limits, rotateNow, false)
		if !errors.Is(err, ErrHistoryFull) || got != nil {
			t.Fatalf("victims %v, err %v; want ErrHistoryFull and no victims", ids(got), err)
		}
	})
	t.Run("[AC-081] 13 recent quiet records cannot be brought to 12: refused, nothing chosen", func(t *testing.T) {
		got, err := PlanRotation(recentOf(ClassQuiet, 13), limits, rotateNow, false)
		if !errors.Is(err, ErrHistoryFull) || got != nil {
			t.Fatalf("victims %v, err %v; want ErrHistoryFull and no victims", ids(got), err)
		}
	})
	t.Run("[AC-081] a refusal in one class discards the deletions planned for the other", func(t *testing.T) {
		h := append(recentOf(ClassQuiet, 13), histRecord(900, ClassPatch, 30*time.Hour, 1000))
		for i := 0; i < 15; i++ {
			h = append(h, histRecord(800+i, ClassPatch, time.Duration(40+i)*time.Hour, 1000))
		}
		got, err := PlanRotation(h, limits, rotateNow, false)
		if !errors.Is(err, ErrHistoryFull) || got != nil {
			t.Fatalf("victims %v, err %v; want a refusal with no victims at all", ids(got), err)
		}
	})
	t.Run("[AC-081] Check now looks only at the quiet number: 16 recent patch records do not stop it", func(t *testing.T) {
		got, err := PlanRotation(recentOf(ClassPatch, 16), limits, rotateNow, true)
		if err != nil || len(got) != 0 {
			t.Fatalf("victims %v, err %v", ids(got), err)
		}
	})
	t.Run("[AC-081] for every limit up to 12 the refusal never happens", func(t *testing.T) {
		for limit := RunLimitMin; limit <= 12; limit++ {
			// At most `limit` records can be recent when a run is admitted: limit-1 that
			// started in the hour, and one that started earlier and ended in it.
			for _, class := range []HistoryClass{ClassPatch, ClassQuiet} {
				h := recentOf(class, limit)
				for i := 0; i < 20; i++ {
					h = append(h, histRecord(700+i+int(class)*100, class, time.Duration(10+i)*time.Hour, 1000))
				}
				if _, err := PlanRotation(h, limits, rotateNow, false); err != nil {
					t.Errorf("limit %d, class %s: %v", limit, class, err)
				}
			}
		}
	})
	t.Run("[AC-081] with a limit of 24 the bounds of 28 records still hold after any admitted plan", func(t *testing.T) {
		h := recentOf(ClassQuiet, 12)
		for i := 0; i < 30; i++ {
			h = append(h, histRecord(600+i, ClassPatch, time.Duration(10+i)*time.Hour, 1000))
		}
		victims, err := PlanRotation(h, limits, rotateNow, false)
		if err != nil {
			t.Fatal(err)
		}
		left := len(h) - len(victims)
		if left+1 > HistoryRecordsAfterRun {
			t.Errorf("%d records after the run, bound %d", left+1, HistoryRecordsAfterRun)
		}
	})
}

func TestRotate_PD_AC071_LimitsLeaveThreeOldRuns(t *testing.T) {
	t.Run("[AC-071] 28 records and 10 MiB remain after a run, at most", func(t *testing.T) {
		if HistoryRecordsAfterRun != 28 || HistoryBytesAfterRun != 10<<20 {
			t.Fatalf("after a run: %d records, %d bytes; want 28 and 10 MiB", HistoryRecordsAfterRun, HistoryBytesAfterRun)
		}
	})
	t.Run("[AC-071] the previous helper completes three runs of any size, and not a fourth of full size", func(t *testing.T) {
		records, bytes := HistoryRecordsAfterRun, int64(HistoryBytesAfterRun)
		for run := 1; run <= 3; run++ {
			// The previous helper refuses at MaxTerminalRecords records, or when the
			// records plus MaxRecordBytes exceed MaxHistoryBytes (io_linux.go, capacity).
			if records >= MaxTerminalRecords || bytes+MaxRecordBytes > MaxHistoryBytes {
				t.Fatalf("old run %d would be refused with %d records and %d bytes", run, records, bytes)
			}
			records++
			bytes += MaxRecordBytes
		}
		if !(records >= MaxTerminalRecords-2 || bytes+MaxRecordBytes > MaxHistoryBytes) {
			t.Errorf("a fourth old run of full size should hit the old limit: %d records, %d bytes", records, bytes)
		}
	})
	t.Run("[AC-071] the limits of the previous helper are unchanged", func(t *testing.T) {
		if MaxTerminalRecords != 32 || MaxHistoryBytes != 16<<20 || MaxRecordBytes != 2<<20 {
			t.Errorf("old limits %d %d %d", MaxTerminalRecords, MaxHistoryBytes, MaxRecordBytes)
		}
	})
	t.Run("[AC-071] 15 and 12 fit the run limit at its default and below", func(t *testing.T) {
		if RunLimitDefault > HistoryQuietRecords || RunLimitDefault > HistoryPatchRecords {
			t.Errorf("default limit %d does not fit the history limits %d and %d", RunLimitDefault, HistoryPatchRecords, HistoryQuietRecords)
		}
	})
}

func TestRunLimit_PD_AC065_CountsTheLastSixtyMinutes(t *testing.T) {
	at := func(ago time.Duration) time.Time { return rotateNow.Add(-ago) }
	starts := []time.Time{at(0), at(time.Minute), at(59*time.Minute + 59*time.Second), at(60 * time.Minute), at(61 * time.Minute), at(5 * time.Hour), at(-time.Hour)}
	t.Run("[AC-065] a start exactly 60 minutes ago, an older one and one in the future do not count", func(t *testing.T) {
		if got := CountRuns(starts, rotateNow); got != 3 {
			t.Errorf("CountRuns = %d, want 3", got)
		}
	})
	t.Run("[AC-065] a run counts again until it is more than 60 minutes old", func(t *testing.T) {
		if !InRunWindow(at(59*time.Minute+59*time.Second), rotateNow) || InRunWindow(at(60*time.Minute), rotateNow) {
			t.Error("the window must be open at 59:59 and closed at 60:00")
		}
	})
	t.Run("[AC-065] a time in the future is not in the window", func(t *testing.T) {
		if InRunWindow(rotateNow.Add(time.Second), rotateNow) {
			t.Error("a start in the future was counted")
		}
	})
}

func TestRotate_PD_AC066_TempFilesNeedAnHourOfDistance(t *testing.T) {
	t.Run("[AC-066] the temporary name is exactly .record- and 32 hex digits", func(t *testing.T) {
		for name, want := range map[string]bool{
			".record-0123456789abcdef0123456789abcdef":   true,
			".record-0123456789abcdef0123456789abcde":    false,
			".record-0123456789abcdef0123456789abcdef0":  false,
			".record-0123456789ABCDEF0123456789ABCDEF":   false,
			"record-0123456789abcdef0123456789abcdef":    false,
			".record-0123456789abcdef0123456789abcdef.x": false,
			"current.json": false,
		} {
			if IsTempRecordName(name) != want {
				t.Errorf("IsTempRecordName(%q) = %v, want %v", name, !want, want)
			}
		}
	})
	t.Run("[AC-066] a file 59 minutes old survives and one 61 minutes old, or 61 minutes ahead, goes", func(t *testing.T) {
		for ago, want := range map[time.Duration]bool{
			59 * time.Minute: false, 60 * time.Minute: false, 61 * time.Minute: true, -59 * time.Minute: false, -61 * time.Minute: true, 0: false,
		} {
			if got := StaleTempFile(rotateNow.Add(-ago), rotateNow); got != want {
				t.Errorf("StaleTempFile(%s ago) = %v, want %v", ago, got, want)
			}
		}
	})
}
