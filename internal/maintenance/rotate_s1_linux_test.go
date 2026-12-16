//go:build linux

package maintenance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tests of the code review of slice 1: S1-03 (the window reaches 60 minutes ahead
// of the clock) and S1-02 (temporary names never refuse a start).

// TestRotate_PD_AC066_AheadOfTheClockIsProtected is S1-03 for the rotation: a
// record that ended less than 60 minutes ahead of the clock is recent and is
// never deleted, and one 60 minutes ahead is deleted before an old one.
func TestRotate_PD_AC066_AheadOfTheClockIsProtected(t *testing.T) {
	store, lines := newHistoryStore(t)
	// 15 old patch records fill the class. Two more are dated ahead of the clock.
	for i := 0; i < 15; i++ {
		writeHistory(t, store, historyOpts{id: i, startedAgo: hours(300 - i)})
	}
	nearer := writeHistory(t, store, historyOpts{id: 20, startedAgo: -(minutes(59) + 59*time.Second), updatedAgo: -(minutes(59) + 59*time.Second)})
	farther := writeHistory(t, store, historyOpts{id: 21, startedAgo: -minutes(60), updatedAgo: -minutes(60)})
	if err := store.Begin(beginRecord(200, historyNow)); err != nil {
		t.Fatalf("Begin = %v", err)
	}
	names := listJSON(t, store)
	if !names[nearer.CommandID+".json"] {
		t.Error("[AC-066] a record that ended 59:59 ahead of the clock was deleted; it is recent and protected")
	}
	if names[farther.CommandID+".json"] {
		t.Error("[AC-066] a record that ended 60:00 ahead of the clock stayed; it is not recent and goes first")
	}
	if names[generatedID(0)+".json"] {
		t.Error("[AC-066] the oldest record stayed although two had to go")
	}
	if !names[generatedID(1)+".json"] {
		t.Error("[AC-066] the second oldest record went; only two records had to go")
	}
	if len(*lines) != 2 || !strings.Contains((*lines)[0], "id="+farther.CommandID) || !strings.Contains((*lines)[1], "id="+generatedID(0)) {
		t.Errorf("[AC-066] journal lines %q; want the record 60:00 ahead first, then the oldest", *lines)
	}
	t.Run("[AC-066] when the only room is a record 59:59 ahead, the run is refused and nothing is deleted", func(t *testing.T) {
		store, lines := newHistoryStore(t)
		for i := 0; i < 16; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: -(minutes(59) + 59*time.Second), updatedAgo: -(minutes(59) + 59*time.Second)})
		}
		before := len(listJSON(t, store))
		if err := store.Begin(beginRecord(200, historyNow)); !errors.Is(err, ErrHistoryFull) {
			t.Fatalf("Begin = %v; want ErrHistoryFull", err)
		}
		if len(listJSON(t, store)) != before || len(*lines) != 0 {
			t.Error("a refused start changed the directory or logged a deletion")
		}
	})
}

// makeNames creates empty files with the given names in the store directory and,
// unless mtime is zero, gives them that modification time.
func makeNames(t *testing.T, store *Store, names []string, mtime time.Time) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(store.path, name)
		if err := os.WriteFile(path, nil, 0640); err != nil {
			t.Fatal(err)
		}
		if !mtime.IsZero() {
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func tempNames(from, n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf(".record-%032x", from+i)
	}
	return names
}

func otherNames(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%08x-61f4-4a4a-b515-243000a43d34.json", i)
	}
	return names
}

func countTemps(t *testing.T, store *Store) int {
	t.Helper()
	entries, err := os.ReadDir(store.path)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if IsTempRecordName(e.Name()) {
			n++
		}
	}
	return n
}

// TestRotate_PD_AC066_ManyTempFilesHealThemselves is S1-02: temporary files never
// cause a refusal, and each admitted run removes up to 1,024 old ones.
func TestRotate_PD_AC066_ManyTempFilesHealThemselves(t *testing.T) {
	old := historyNow.Add(-3 * time.Hour)
	run := func(t *testing.T, store *Store, id int) error {
		t.Helper()
		rec := beginRecord(id, historyNow.Add(time.Duration(id)*time.Second))
		if err := store.Begin(rec); err != nil {
			return err
		}
		return store.Finish(finishRecord(rec, SuccessSummary))
	}
	t.Run("[AC-066] 257 old temporary files: the run is admitted and all are gone", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, 257), old)
		if err := run(t, store, 200); err != nil {
			t.Fatalf("the run was refused because of temporary files: %v", err)
		}
		if n := countTemps(t, store); n != 0 {
			t.Errorf("%d temporary files remain, want 0", n)
		}
	})
	t.Run("[AC-066] 1,025 old temporary files: one is left after the first run and none after the second", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, maxTempNames+1), old)
		if err := run(t, store, 200); err != nil {
			t.Fatalf("first run: %v", err)
		}
		if n := countTemps(t, store); n != 1 {
			t.Fatalf("%d temporary files remain after the first run, want exactly 1", n)
		}
		if err := run(t, store, 201); err != nil {
			t.Fatalf("second run: %v", err)
		}
		if n := countTemps(t, store); n != 0 {
			t.Errorf("%d temporary files remain after the second run, want 0", n)
		}
	})
	t.Run("[AC-066] 300 fresh temporary files: the run is admitted and all stay", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, 300), historyNow.Add(-10*time.Minute))
		if err := run(t, store, 200); err != nil {
			t.Fatalf("the run was refused because of fresh temporary files: %v", err)
		}
		if n := countTemps(t, store); n != 300 {
			t.Errorf("%d temporary files remain, want all 300: a file that young may belong to riot-agent-apply", n)
		}
	})
	t.Run("[AC-066] the limit check never refuses because of temporary files", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, 3000), old)
		if err := store.CheckRunLimit(historyNow, 12); err != nil {
			t.Fatalf("CheckRunLimit = %v", err)
		}
	})
	t.Run("[AC-066] 256 names that are not temporary files are listed, 257 are refused", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, otherNames(maxHistoryEntries), time.Time{})
		names, temps, err := store.listNames()
		if err != nil || len(names) != maxHistoryEntries || len(temps) != 0 {
			t.Fatalf("256 names: %d names %d temps err %v", len(names), len(temps), err)
		}
		makeNames(t, store, otherNames(maxHistoryEntries + 1)[maxHistoryEntries:], time.Time{})
		if _, _, err := store.listNames(); err == nil || !strings.Contains(err.Error(), "operator review") {
			t.Fatalf("257 names: err %v; want a refusal for operator review", err)
		}
	})
	t.Run("[AC-066] current.json and update.json count among the 256", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, otherNames(maxHistoryEntries-1), time.Time{})
		makeNames(t, store, []string{"current.json"}, time.Time{})
		if _, _, err := store.listNames(); err != nil {
			t.Fatalf("255 names and current.json: %v", err)
		}
		makeNames(t, store, []string{"update.json"}, time.Time{})
		if _, _, err := store.listNames(); err == nil {
			t.Fatal("255 names, current.json and update.json are 257 and must be refused")
		}
	})
	t.Run("[AC-066] only 1,024 temporary names are remembered, with any number on disk", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, 2*maxTempNames+5), time.Time{})
		names, temps, err := store.listNames()
		if err != nil || len(names) != 0 || len(temps) != maxTempNames {
			t.Fatalf("%d names %d temps err %v; want 0 names and %d temps", len(names), len(temps), err, maxTempNames)
		}
	})
	t.Run("[AC-066] LatestExtraStart uses the same listing: temporary names never refuse, 257 other names do", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		makeNames(t, store, tempNames(0, 1500), old)
		if _, found, err := store.LatestExtraStart("dietpi"); err != nil || found {
			t.Fatalf("LatestExtraStart with 1,500 temporary files = %v %v", found, err)
		}
		store, _ = newHistoryStore(t)
		makeNames(t, store, otherNames(maxHistoryEntries+1), time.Time{})
		if _, _, err := store.LatestExtraStart("dietpi"); err == nil || !strings.Contains(err.Error(), "operator review") {
			t.Fatalf("LatestExtraStart with 257 other names = %v; want a refusal for operator review", err)
		}
	})
}
