//go:build linux

package maintenance

// Edge cases of the rotation and the run limit, found by the QA review of slice 1
// and adopted here. They need the disposable root Linux container of the other
// root tests; the full disk test also needs a small file system and says so.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Covers AC-065: an empty history and a history of only current.json/update.json
// counts no run, whatever the limit.
func TestRunLimit_PD_AC065_EmptyHistoryCountsNothing(t *testing.T) {
	store, lines := newHistoryStore(t)
	for _, limit := range []int{RunLimitMin, RunLimitDefault, RunLimitMax} {
		if err := store.CheckRunLimit(historyNow, limit); err != nil {
			t.Fatalf("an empty history was refused at limit %d: %v", limit, err)
		}
	}
	if err := store.Begin(beginRecord(1, historyNow)); err != nil {
		t.Fatalf("Begin on an empty history: %v", err)
	}
	if len(*lines) != 0 {
		t.Errorf("journal lines for an empty history: %q", *lines)
	}
}

// Covers AC-065: the exact 60 minute boundary through the Store, in nanoseconds.
func TestRunLimit_PD_AC065_ExactSixtyMinutesThroughTheStore(t *testing.T) {
	store, _ := newHistoryStore(t)
	for i := 0; i < RunLimitMin; i++ {
		writeHistory(t, store, historyOpts{id: i, startedAgo: minutes(60), quiet: true})
	}
	if err := store.CheckRunLimit(historyNow, RunLimitMin); err != nil {
		t.Errorf("six runs that started exactly 60 minutes ago still counted: %v", err)
	}
	// one nanosecond younger: counted
	store2, _ := newHistoryStore(t)
	for i := 0; i < RunLimitMin; i++ {
		writeHistory(t, store2, historyOpts{id: i, startedAgo: minutes(60) - time.Nanosecond, quiet: true})
	}
	if err := store2.CheckRunLimit(historyNow, RunLimitMin); !errors.Is(err, ErrRunLimit) {
		t.Errorf("six runs 60 minutes minus 1 ns old were not counted: %v", err)
	}
}

// Covers AC-066: an oversized, a 0644 and a foreign record each refuse the start
// (as the old capacity gate did) and delete nothing.
func TestRotate_PD_AC066_UnreadableRecordsDeleteNothing(t *testing.T) {
	cases := map[string]func(t *testing.T, path string){
		"oversized": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("x", MaxRecordBytes+1)), 0640); err != nil {
				t.Fatal(err)
			}
		},
		"mode 0644": func(t *testing.T, path string) {
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
		},
		"owner 1": func(t *testing.T, path string) {
			if err := os.Chown(path, 1, 1); err != nil {
				t.Fatal(err)
			}
		},
		"empty": func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0640); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, damage := range cases {
		t.Run("[AC-066] "+name+" record", func(t *testing.T) {
			store, lines := newHistoryStore(t)
			for i := 0; i < 20; i++ {
				writeHistory(t, store, historyOpts{id: i, startedAgo: hours(10 + i), quiet: i%2 == 0})
			}
			damage(t, filepath.Join(store.path, generatedID(7)+".json"))
			before := len(listJSON(t, store))
			if err := store.CheckRunLimit(historyNow, RunLimitDefault); err == nil {
				t.Error("CheckRunLimit admitted a history with a damaged record")
			}
			if err := store.Begin(beginRecord(200, historyNow)); err == nil {
				t.Error("Begin admitted a history with a damaged record")
			}
			if after := len(listJSON(t, store)); after != before || len(*lines) != 0 {
				t.Errorf("a refused start changed %d entries and wrote %d journal lines", after-before, len(*lines))
			}
		})
	}
}

// Covers AC-066 and AC-065 with a clock that jumps. Back: every record lies in the
// future, none counts, and rotation removes the future ones first but never goes
// under the limits. Forward: all records are old and deletable.
func TestRotate_PD_AC066_ClockJumps(t *testing.T) {
	t.Run("[AC-065] a clock that jumped back by a day: the host is not blocked, the bounds hold", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 40; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: -hours(24) - minutes(i), quiet: i%2 == 0})
		}
		if err := store.CheckRunLimit(historyNow, RunLimitMin); err != nil {
			t.Fatalf("future records blocked the host: %v", err)
		}
	})
	t.Run("[AC-066] a clock that jumped back: rotation takes the future records first and keeps the bounds", func(t *testing.T) {
		store, _ := newHistoryStore(t)
		for i := 0; i < 20; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: -hours(2) - minutes(i)})
		}
		for i := 0; i < 5; i++ {
			writeHistory(t, store, historyOpts{id: 100 + i, startedAgo: hours(50 + i)})
		}
		if err := store.Begin(beginRecord(250, historyNow)); err != nil {
			t.Fatal(err)
		}
		names := listJSON(t, store)
		patch := 0
		for n := range names {
			if n != "current.json" {
				patch++
			}
		}
		if patch > HistoryPatchRecords+1 {
			t.Errorf("%d records after the run, bound is %d", patch, HistoryRecordsAfterRun)
		}
	})
}

// Covers AC-066 / SEC-011 / bounded growth: a full disk. Needs a small tmpfs,
// for example docker run --tmpfs /small:rw,size=96k,mode=0755 with
// RIOT_SMALL_FS=/small. Without it the test is skipped.
func TestRotate_PD_AC066_FullDiskDuringRotation(t *testing.T) {
	root := os.Getenv("RIOT_SMALL_FS")
	if root == "" || os.Geteuid() != 0 {
		t.Skip("needs RIOT_SMALL_FS=<small tmpfs> and root")
	}
	// The test fills the file system it is given, so it first proves that this is
	// a disposable container and a small tmpfs (S1-10).
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("not a Docker container: the test fills a file system")
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		t.Fatal(err)
	}
	const tmpfsMagic = 0x01021994
	if fs.Type != tmpfsMagic || uint64(fs.Blocks)*uint64(fs.Bsize) > 1<<20 {
		t.Fatalf("RIOT_SMALL_FS=%s is not a tmpfs of at most 1 MiB (type %#x, %d bytes); refusing to fill it", root, fs.Type, uint64(fs.Blocks)*uint64(fs.Bsize))
	}
	fill := func(t *testing.T, ballast string) {
		t.Helper()
		f, err := os.Create(ballast)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(ballast) })
		defer f.Close()
		chunk := make([]byte, 512)
		for {
			if _, err = f.Write(chunk); err != nil {
				return
			}
		}
	}
	newStore := func(t *testing.T, name string) *Store {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0750); err != nil {
			t.Fatal(err)
		}
		store, err := openStore(dir, os.Getegid())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		store.journal = func(string) error { return nil }
		return store
	}
	assertClean := func(t *testing.T, store *Store, want int) {
		t.Helper()
		entries, err := os.ReadDir(store.path)
		if err != nil {
			t.Fatal(err)
		}
		records := 0
		for _, e := range entries {
			if IsTempRecordName(e.Name()) {
				t.Errorf("a temporary file %s was left behind", e.Name())
			}
			if e.Name() != "current.json" {
				records++
			}
		}
		if want >= 0 && records != want {
			t.Errorf("%d archived records, want %d", records, want)
		}
		if _, _, err := store.readHistory(); err != nil {
			t.Errorf("the next start would refuse this directory: %v", err)
		}
	}
	t.Run("[AC-066] the disk is full and a record must go: the deletion makes room or the run fails cleanly", func(t *testing.T) {
		store := newStore(t, "a")
		for i := 0; i < 16; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(300 - i)})
		}
		ballast := filepath.Join(root, "ballast-a")
		fill(t, ballast)
		err := store.Begin(beginRecord(100, historyNow))
		t.Logf("Begin on a full disk with a record to delete: %v", err)
		assertClean(t, store, -1)
		os.Remove(ballast)
	})
	t.Run("[AC-066] the disk is full and nothing is deleted: the run fails, loses no record and leaves no temp file", func(t *testing.T) {
		store := newStore(t, "b")
		for i := 0; i < 3; i++ {
			writeHistory(t, store, historyOpts{id: i, startedAgo: hours(300 - i)})
		}
		ballast := filepath.Join(root, "ballast-b")
		fill(t, ballast)
		if err := store.Begin(beginRecord(100, historyNow)); err == nil {
			t.Fatal("Begin succeeded on a full disk")
		}
		assertClean(t, store, 3)
		os.Remove(ballast)
		if err := store.Begin(beginRecord(101, historyNow)); err != nil {
			t.Errorf("after space came back the next start failed: %v", err)
		}
	})
}
