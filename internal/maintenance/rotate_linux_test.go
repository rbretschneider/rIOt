//go:build linux

package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// historyNow is the clock of these tests. Every record and every Begin is
// placed relative to it, so nothing depends on the real time.
var historyNow = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }
func hours(n int) time.Duration   { return time.Duration(n) * time.Hour }

type historyOpts struct {
	id         int
	mode       string
	startedAgo time.Duration
	// updatedAgo defaults to a minute after the start, or to the start itself.
	updatedAgo time.Duration
	quiet      bool
	// pad adds bytes of harmless output to the record.
	pad int
}

func (o historyOpts) record() Record {
	if o.mode == "" {
		o.mode = "full"
	}
	started := historyNow.Add(-o.startedAgo)
	updated := started.Add(time.Minute)
	if o.updatedAgo != 0 {
		updated = historyNow.Add(-o.updatedAgo)
	}
	if updated.After(historyNow) && o.startedAgo >= 0 && o.updatedAgo == 0 {
		updated = started
	}
	output := quietSteps
	if !o.quiet {
		output = strings.Replace(quietSteps, "0 upgraded, 0 newly installed", "3 upgraded, 0 newly installed", 1)
	}
	if o.mode == "repair" {
		output = "\n[configure]\n\n[audit]\n\n[check]\nReading package lists...\n"
		if !o.quiet {
			output = "\n[configure]\nSetting up foo (1.0) ...\n\n[audit]\n\n[check]\n"
		}
	}
	if o.pad > 0 {
		output += "\n[note]\n" + strings.Repeat("x", o.pad)
	}
	finished := updated
	return Record{
		Version: 1, CommandID: generatedID(o.id), Mode: o.mode, StartedAt: started, UpdatedAt: updated, FinishedAt: &finished,
		Phase: "finished", Outcome: "success", Output: output, Summary: SuccessSummary,
	}
}

// writeHistory writes one finished record straight into the history directory,
// as an earlier run would have left it.
func writeHistory(t *testing.T, store *Store, o historyOpts) Record {
	t.Helper()
	rec := o.record()
	if err := rec.Validate(); err != nil {
		t.Fatalf("test record %d is invalid: %v", o.id, err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.path, rec.CommandID+".json"), data, 0640); err != nil {
		t.Fatal(err)
	}
	return rec
}

func newHistoryStore(t *testing.T) (*Store, *[]string) {
	t.Helper()
	store, err := openStore(trustedDir(t), os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	var lines []string
	store.journal = func(line string) error { lines = append(lines, line); return nil }
	return store, &lines
}

func beginRecord(id int, at time.Time) Record {
	return Record{Version: 1, CommandID: generatedID(id), Mode: "full", StartedAt: at, UpdatedAt: at, Phase: "accepted", Outcome: "running"}
}

func finishRecord(rec Record, summary string) Record {
	finished := rec.StartedAt.Add(time.Minute)
	rec.UpdatedAt, rec.FinishedAt, rec.Phase, rec.Outcome, rec.Output, rec.Summary = finished, &finished, "finished", "success", quietSteps, summary
	return rec
}

func listJSON(t *testing.T, store *Store) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(store.path)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	return names
}

func TestRotate_PD_AC066_QuietRunsEvictNoPatchRecord(t *testing.T) {
	store, lines := newHistoryStore(t)
	// 16 records of class patch, old enough to be deletable. The oldest has id 0.
	for i := 0; i < 16; i++ {
		writeHistory(t, store, historyOpts{id: i, mode: "full", startedAgo: hours(300 - i)})
	}
	for run := 0; run < 40; run++ {
		at := historyNow.Add(time.Duration(run) * minutes(61))
		rec := beginRecord(100+run, at)
		if err := store.Begin(rec); err != nil {
			t.Fatalf("quiet run %d: %v", run, err)
		}
		if err := store.Finish(finishRecord(rec, SuccessSummary)); err != nil {
			t.Fatalf("finish quiet run %d: %v", run, err)
		}
		if n := len(listJSON(t, store)); n > HistoryRecordsAfterRun+2 {
			t.Fatalf("after run %d the directory has %d entries, more than %d records plus current.json and a margin", run, n, HistoryRecordsAfterRun)
		}
	}
	names := listJSON(t, store)
	patch := 0
	for i := 0; i < 16; i++ {
		if names[generatedID(i)+".json"] {
			patch++
		}
	}
	if patch != 15 {
		t.Errorf("%d of the 16 patch records remain, want 15", patch)
	}
	if names[generatedID(0)+".json"] {
		t.Error("the oldest patch record should be the one that went")
	}
	patchLines := 0
	for _, l := range *lines {
		for i := 0; i < 16; i++ {
			if strings.Contains(l, "id="+generatedID(i)+" ") {
				patchLines++
			}
		}
	}
	if patchLines != 1 {
		t.Errorf("%d journal lines name a patch record, want exactly 1", patchLines)
	}
}

var removalLine = regexp.MustCompile(`^history removed id=[0-9a-f-]{36} mode=(full|security|repair) outcome=(success|error|interrupted) started=\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ sha256=[0-9a-f]{64}$`)

func TestRotate_PD_AC066_JournalLinePerDeletion(t *testing.T) {
	t.Run("[AC-066] each removed record has one line with its id, mode, outcome, start and hash", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		hashes := map[string]string{}
		for i := 0; i < 14; i++ {
			rec := writeHistory(t, store, historyOpts{id: i, mode: []string{"full", "security", "repair"}[i%3], startedAgo: hours(100 - i), quiet: true})
			data, _ := os.ReadFile(filepath.Join(store.path, rec.CommandID+".json"))
			sum := sha256.Sum256(data)
			hashes[rec.CommandID] = hex.EncodeToString(sum[:])
		}
		if err := store.Begin(beginRecord(200, historyNow)); err != nil {
			t.Fatal(err)
		}
		if len(*lines) != 2 {
			t.Fatalf("%d journal lines for 2 deleted records: %q", len(*lines), *lines)
		}
		for i, l := range *lines {
			if !removalLine.MatchString(l) || len(l) > 250 {
				t.Errorf("line %q does not have the documented form or is over 250 bytes (%d)", l, len(l))
			}
			id := generatedID(i)
			if !strings.Contains(l, "id="+id) || !strings.HasSuffix(l, "sha256="+hashes[id]) {
				t.Errorf("line %d = %q; want the oldest records in order, with the hash of the file as it was", i, l)
			}
			if listJSON(t, store)[id+".json"] {
				t.Errorf("record %s was logged but is still there", id)
			}
		}
	})
	t.Run("[AC-066] a line that cannot be written keeps its record and stops the run", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 14; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(100 - i), quiet: true})
		}
		store.journal = func(string) error { return errors.New("journal closed") }
		err := store.Begin(beginRecord(200, historyNow))
		if err == nil || !strings.Contains(err.Error(), "kept") {
			t.Fatalf("Begin = %v; want a refusal that says the record was kept", err)
		}
		names := listJSON(t, store)
		for i := 0; i < 14; i++ {
			if !names[generatedID(i)+".json"] {
				t.Errorf("record %d was deleted although its line could not be written", i)
			}
		}
		if names["current.json"] {
			t.Error("a record was written for a refused run")
		}
	})
	t.Run("[AC-066] a failure after the first deletion leaves fewer valid records and nothing else", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 14; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(100 - i), quiet: true})
		}
		calls := 0
		store.journal = func(string) error {
			calls++
			if calls == 2 {
				return errors.New("journal closed")
			}
			return nil
		}
		if err := store.Begin(beginRecord(200, historyNow)); err == nil {
			t.Fatal("Begin succeeded although the second line failed")
		}
		if names := listJSON(t, store); names[generatedID(0)+".json"] || !names[generatedID(1)+".json"] || len(names) != 13 {
			t.Fatalf("directory after the partial deletion: %v", names)
		}
		store.journal = func(string) error { return nil }
		if err := store.Begin(beginRecord(201, historyNow)); err != nil {
			t.Fatalf("a retry after the failure: %v", err)
		}
	})
}

func TestRotate_PD_AC066_FreshTempFileSurvives(t *testing.T) {
	newTemp := func(t *testing.T, store *Store, suffix string, age time.Duration) string {
		t.Helper()
		name := ".record-" + strings.Repeat(suffix, 32)
		path := filepath.Join(store.path, name)
		if err := os.WriteFile(path, []byte("{}"), 0640); err != nil {
			t.Fatal(err)
		}
		at := historyNow.Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return name
	}
	t.Run("[AC-066] a temporary file of the last hour survives, and a run still starts beside it", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		fresh := newTemp(t, store, "a", minutes(5))
		justInside := newTemp(t, store, "b", minutes(59))
		if err := store.Begin(beginRecord(1, historyNow)); err != nil {
			t.Fatal(err)
		}
		names := listJSON(t, store)
		if !names[fresh] || !names[justInside] {
			t.Errorf("a live temporary file was removed: %v", names)
		}
	})
	t.Run("[AC-066] a temporary file more than an hour old, or an hour in the future, is removed", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		old := newTemp(t, store, "c", minutes(61))
		ahead := newTemp(t, store, "d", -minutes(61))
		if err := store.Begin(beginRecord(1, historyNow)); err != nil {
			t.Fatal(err)
		}
		names := listJSON(t, store)
		if names[old] || names[ahead] {
			t.Errorf("a stale temporary file was kept: %v", names)
		}
	})
	t.Run("[AC-066] a temporary name that is a link, has two links or is not a file is not touched", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		link := ".record-" + strings.Repeat("e", 32)
		if err := os.Symlink("/etc/passwd", filepath.Join(store.path, link)); err != nil {
			t.Fatal(err)
		}
		dir := ".record-" + strings.Repeat("f", 32)
		if err := os.Mkdir(filepath.Join(store.path, dir), 0750); err != nil {
			t.Fatal(err)
		}
		hard := newTemp(t, store, "0", hours(5))
		if err := os.Link(filepath.Join(store.path, hard), filepath.Join(store.path, ".record-"+strings.Repeat("1", 32))); err != nil {
			t.Fatal(err)
		}
		other := ".record-" + strings.Repeat("1", 32)
		at := historyNow.Add(-hours(5))
		_ = os.Chtimes(filepath.Join(store.path, other), at, at)
		if err := store.Begin(beginRecord(1, historyNow)); err != nil {
			t.Fatal(err)
		}
		names := listJSON(t, store)
		for _, n := range []string{link, dir, hard, other} {
			if !names[n] {
				t.Errorf("%s was removed although it is not a lone regular file", n)
			}
		}
		if data, err := os.ReadFile("/etc/passwd"); err != nil || len(data) == 0 {
			t.Error("the link target was damaged")
		}
	})
	t.Run("[AC-066] no temporary file is removed when the run is refused", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		old := newTemp(t, store, "9", hours(5))
		for i := 0; i < 16; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(5 + i), updatedAgo: minutes(4 + i)})
		}
		if err := store.Begin(beginRecord(100, historyNow)); !errors.Is(err, ErrHistoryFull) {
			t.Fatalf("Begin = %v; want ErrHistoryFull", err)
		}
		if !listJSON(t, store)[old] {
			t.Error("a refused run deleted a temporary file")
		}
	})
	t.Run("[AC-066] a failed write removes its own temporary file", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		var prior unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_FSIZE, &prior); err != nil {
			t.Skip("no file size limit available:", err)
		}
		signal.Ignore(syscall.SIGXFSZ)
		defer signal.Reset(syscall.SIGXFSZ)
		if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 16, Max: prior.Max}); err != nil {
			t.Skip("cannot lower the file size limit:", err)
		}
		err := atomicWrite(store.dir, "target.json", []byte(strings.Repeat("y", 4096)), 0640, 0, store.gid, false)
		if restoreErr := unix.Setrlimit(unix.RLIMIT_FSIZE, &prior); restoreErr != nil {
			t.Fatal(restoreErr)
		}
		if err == nil {
			t.Fatal("the oversize write succeeded; the fixture did not fail it")
		}
		if names := listJSON(t, store); len(names) != 0 {
			t.Errorf("a failed write left %v behind", names)
		}
	})
	t.Run("[AC-066] a successful write leaves no temporary file", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		if err := atomicWrite(store.dir, "target.json", []byte("{}"), 0640, 0, store.gid, false); err != nil {
			t.Fatal(err)
		}
		if names := listJSON(t, store); len(names) != 1 || !names["target.json"] {
			t.Errorf("directory = %v", names)
		}
	})
	t.Run("[AC-066] the DietPi interval lookup skips temporary files", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		newTemp(t, store, "a", minutes(5))
		if _, _, err := store.LatestExtraStart("dietpi"); err != nil {
			t.Fatalf("LatestExtraStart with a temporary file present: %v", err)
		}
	})
}

func TestRotate_PD_AC055_ForeignEntriesAreStillRefused(t *testing.T) {
	for _, name := range []string{"stranger.txt", ".record-short", "3db2d182-61f4-4a4a-b515-243000a43d34.json.bak", ".record-" + strings.Repeat("G", 32)} {
		t.Run("[AC-055] "+name+" refuses the run and deletes nothing", func(t *testing.T) {
			store, lines := newHistoryStore(t)
			for i := 0; i < 14; i++ {
				writeHistory(t, store, historyOpts{id: i, startedAgo: hours(100 - i), quiet: true})
			}
			if err := os.WriteFile(filepath.Join(store.path, name), []byte("x"), 0640); err != nil {
				t.Fatal(err)
			}
			if err := store.Begin(beginRecord(200, historyNow)); err == nil {
				t.Fatal("Begin accepted a foreign entry")
			}
			if len(*lines) != 0 || len(listJSON(t, store)) != 15 {
				t.Errorf("a refused run changed the directory: %d lines, %d entries", len(*lines), len(listJSON(t, store)))
			}
		})
	}
	t.Run("[AC-055] a record that does not parse refuses the run", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		if err := os.WriteFile(filepath.Join(store.path, generatedID(5)+".json"), []byte("{broken"), 0640); err != nil {
			t.Fatal(err)
		}
		if err := store.Begin(beginRecord(200, historyNow)); err == nil {
			t.Fatal("Begin accepted a damaged record")
		}
	})
	t.Run("[AC-055] a record of the wrong owner refuses the run", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		rec := writeHistory(t, store, historyOpts{id: 3, startedAgo: hours(9)})
		if err := os.Chown(filepath.Join(store.path, rec.CommandID+".json"), 1, 1); err != nil {
			t.Fatal(err)
		}
		if err := store.Begin(beginRecord(200, historyNow)); err == nil {
			t.Fatal("Begin accepted a record owned by another account")
		}
	})
	t.Run("[AC-055] the directory listing is bounded: 257 names that are not temporary files are refused", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < maxHistoryEntries+1; i++ {
			name := fmt.Sprintf("%08x-61f4-4a4a-b515-243000a43d34.json", i)
			if err := os.WriteFile(filepath.Join(store.path, name), nil, 0640); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.Begin(beginRecord(200, historyNow)); err == nil || !strings.Contains(err.Error(), "operator review") {
			t.Fatalf("Begin = %v; want a refusal for operator review", err)
		}
	})
}

func TestRotate_PD_AC066_ByteLimitsAndPins(t *testing.T) {
	t.Run("[AC-066] the byte limit of the quiet class removes the oldest quiet records", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 10; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(50 - i), quiet: true, pad: 230 << 10})
		}
		if err := store.Begin(beginRecord(200, historyNow)); err != nil {
			t.Fatal(err)
		}
		var total int64
		entries, _ := os.ReadDir(store.path)
		for _, e := range entries {
			if e.Name() == "current.json" {
				continue
			}
			info, _ := e.Info()
			total += info.Size()
		}
		if total > HistoryQuietBytes {
			t.Errorf("quiet class holds %d bytes, limit %d", total, HistoryQuietBytes)
		}
		if len(*lines) < 1 || !strings.Contains((*lines)[0], "id="+generatedID(0)+" ") {
			t.Errorf("the oldest record should go first: %q", *lines)
		}
	})
	t.Run("[AC-066] the archive of the command in current.json is never deleted", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		var oldest Record
		for i := 0; i < 13; i++ {
			rec := writeHistory(t, store, historyOpts{id: i, startedAgo: hours(100 - i), quiet: true})
			if i == 0 {
				oldest = rec
			}
		}
		if err := store.Save(oldest); err != nil {
			t.Fatal(err)
		}
		if err := store.Begin(beginRecord(200, historyNow)); err != nil {
			t.Fatal(err)
		}
		names := listJSON(t, store)
		if !names[oldest.CommandID+".json"] || names[generatedID(1)+".json"] {
			t.Errorf("the pinned archive must stay and the next oldest go: %v", names)
		}
	})
	t.Run("[AC-066] a record dated in the future goes before the oldest", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 12; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(100 - i), quiet: true})
		}
		writeHistory(t, store, historyOpts{id: 50, startedAgo: -hours(30), quiet: true})
		if err := store.Begin(beginRecord(200, historyNow)); err != nil {
			t.Fatal(err)
		}
		if len(*lines) != 1 || !strings.Contains((*lines)[0], "id="+generatedID(50)+" ") {
			t.Errorf("lines = %q; want the future-dated record only", *lines)
		}
	})
}

func TestRotate_PD_AC081_LimitAboveTwelveDeletesNothingRecent(t *testing.T) {
	const limit24 = 24
	snapshot := func(t *testing.T, store *Store) string {
		t.Helper()
		var parts []string
		for name := range listJSON(t, store) {
			data, _ := os.ReadFile(filepath.Join(store.path, name))
			sum := sha256.Sum256(data)
			parts = append(parts, name+":"+hex.EncodeToString(sum[:4]))
		}
		sortStrings(parts)
		return strings.Join(parts, ",")
	}
	t.Run("[AC-081] 16 recent records of class patch: a limit of 24 admits the run and rotation refuses it", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 16; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(5 + 2*i), updatedAgo: minutes(4 + 2*i)})
		}
		before := snapshot(t, store)
		if err := store.CheckRunLimit(historyNow, limit24); err != nil {
			t.Fatalf("the run limit of 24 should admit 16 runs: %v", err)
		}
		if err := store.Begin(beginRecord(200, historyNow)); !errors.Is(err, ErrHistoryFull) {
			t.Fatalf("Begin = %v; want ErrHistoryFull", err)
		}
		if after := snapshot(t, store); after != before || len(*lines) != 0 {
			t.Errorf("a refused run changed the directory or wrote %d journal lines", len(*lines))
		}
	})
	t.Run("[AC-081] 13 recent records of class quiet: refused, nothing deleted", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 13; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(5 + 2*i), updatedAgo: minutes(4 + 2*i), quiet: true})
		}
		before := snapshot(t, store)
		if err := store.CheckRunLimit(historyNow, limit24); err != nil {
			t.Fatal(err)
		}
		if err := store.Begin(beginRecord(200, historyNow)); !errors.Is(err, ErrHistoryFull) {
			t.Fatalf("Begin = %v; want ErrHistoryFull", err)
		}
		if after := snapshot(t, store); after != before || len(*lines) != 0 {
			t.Errorf("a refused run changed the directory or wrote %d journal lines", len(*lines))
		}
	})
	t.Run("[AC-081] with a limit of 24 and 23 recent runs the bounds of 28 records and 10 MiB still hold", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 11; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(5 + 2*i), updatedAgo: minutes(4 + 2*i), quiet: true})
		}
		for i := 0; i < 12; i++ {
			writeHistory(t, store, historyOpts{id: 100 + i, startedAgo: minutes(30 + i), updatedAgo: minutes(29 + i)})
		}
		for i := 0; i < 20; i++ {
			writeHistory(t, store, historyOpts{id: 200 + i, startedAgo: hours(10 + i), quiet: i%2 == 0})
		}
		if err := store.CheckRunLimit(historyNow, limit24); err != nil {
			t.Fatal(err)
		}
		if err := store.Begin(beginRecord(250, historyNow)); err != nil {
			t.Fatal(err)
		}
		n := len(listJSON(t, store)) - 1 // current.json is a copy
		if n+1 > HistoryRecordsAfterRun {
			t.Errorf("%d records after the run, bound %d", n+1, HistoryRecordsAfterRun)
		}
	})
	t.Run("[AC-081] for every limit up to 12 the refusal never happens", func(t *testing.T) {
		for limit := RunLimitMin; limit <= 12; limit++ {
			store, _ := newHistoryStore(t)
			for i := 0; i < limit; i++ {
				writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(5 + 2*i), updatedAgo: minutes(4 + 2*i), quiet: i%2 == 0})
			}
			for i := 0; i < 20; i++ {
				writeHistory(t, store, historyOpts{id: 100 + i, startedAgo: hours(10 + i), quiet: i%2 == 0})
			}
			if err := store.Begin(beginRecord(250, historyNow)); err != nil {
				t.Errorf("limit %d: %v", limit, err)
			}
		}
	})
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestRunLimit_PD_AC065_CountsRunsOfEveryMode(t *testing.T) {
	for _, limit := range []int{6, 12, 24} {
		t.Run(fmt.Sprintf("[AC-065] with a limit of %d the next run is refused and an hour later it is admitted", limit), func(t *testing.T) {
			store, _ := newHistoryStore(t)
			modes := []string{"full", "security", "repair"}
			for i := 0; i < limit; i++ {
				if err := store.CheckRunLimit(historyNow, limit); err != nil {
					t.Fatalf("run %d of %d was refused: %v", i+1, limit, err)
				}
				writeHistory(t, store, historyOpts{id: i, mode: modes[i%3], startedAgo: minutes(1 + 2*i), quiet: i%2 == 0})
			}
			if err := store.CheckRunLimit(historyNow, limit); !errors.Is(err, ErrRunLimit) {
				t.Fatalf("run %d was admitted: %v", limit+1, err)
			}
			oldest := historyNow.Add(-minutes(1 + 2*(limit-1)))
			if err := store.CheckRunLimit(oldest.Add(60*time.Minute-time.Second), limit); !errors.Is(err, ErrRunLimit) {
				t.Errorf("a second before the oldest run is 60 minutes old the run was admitted: %v", err)
			}
			if err := store.CheckRunLimit(oldest.Add(60*time.Minute+time.Second), limit); err != nil {
				t.Errorf("a second after the oldest run is 60 minutes old the run was refused: %v", err)
			}
		})
	}
	t.Run("[AC-065] the thirteenth run in an hour is refused at the default limit", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < RunLimitDefault; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(i + 1), quiet: true})
		}
		if err := store.CheckRunLimit(historyNow, RunLimitDefault); !errors.Is(err, ErrRunLimit) || !strings.Contains(err.Error(), "12 runs started") {
			t.Fatalf("CheckRunLimit = %v", err)
		}
	})
	t.Run("[AC-065] an unfinished run counts, and counts once beside its archive", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 5; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(10 + i)})
		}
		running := beginRecord(77, historyNow.Add(-minutes(3)))
		if err := store.Save(running); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckRunLimit(historyNow, 6); !errors.Is(err, ErrRunLimit) {
			t.Fatalf("5 archived and 1 unfinished are 6 runs: %v", err)
		}
		if err := store.CheckRunLimit(historyNow, 7); err != nil {
			t.Fatalf("the unfinished run was counted twice or not at all: %v", err)
		}
		done := writeHistory(t, store, historyOpts{id: 77, startedAgo: minutes(3), quiet: true})
		if err := store.Save(done); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckRunLimit(historyNow, 7); err != nil {
			t.Fatalf("a run and its archive were counted twice: %v", err)
		}
	})
	t.Run("[AC-065] a start less than 60 minutes in the future is counted (S1-03)", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 8; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: -minutes(10 + i), updatedAgo: -minutes(11 + i)})
		}
		if err := store.CheckRunLimit(historyNow, 6); !errors.Is(err, ErrRunLimit) {
			t.Fatalf("records 10 to 17 minutes ahead of the clock must count: %v", err)
		}
	})
	t.Run("[AC-065] a start 60 minutes or more in the future is not counted", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 8; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: -minutes(60 + i), updatedAgo: -minutes(61 + i)})
		}
		if err := store.CheckRunLimit(historyNow, 6); err != nil {
			t.Fatalf("records an hour or more ahead blocked the host: %v", err)
		}
	})
	t.Run("[AC-065] a record that cannot be read refuses, and counts nothing", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		if err := os.WriteFile(filepath.Join(store.path, generatedID(1)+".json"), []byte("{"), 0640); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckRunLimit(historyNow, 12); err == nil || errors.Is(err, ErrRunLimit) {
			t.Fatalf("CheckRunLimit = %v; want a read error", err)
		}
	})
	t.Run("[AC-065] checking the limit writes nothing", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 20; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(10 + i), quiet: true})
		}
		before := len(listJSON(t, store))
		if err := store.CheckRunLimit(historyNow, 12); err != nil {
			t.Fatal(err)
		}
		if len(listJSON(t, store)) != before || len(*lines) != 0 {
			t.Error("CheckRunLimit changed the directory or logged")
		}
	})
}
