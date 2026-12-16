//go:build linux

package maintenance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRotate_PD_AC066_UpdateFileReplacedWhileReadGetsOneMoreTry is S1-09:
// riot-agent-apply replaces update.json without the lock, and a start that opens
// the file just before must not be refused for that. The replacement happens
// through a seam between the open and the check, so no timing is involved.
func TestRotate_PD_AC066_UpdateFileReplacedWhileReadGetsOneMoreTry(t *testing.T) {
	setup := func(t *testing.T, replacements int) (*Store, *int) {
		t.Helper()
		store, _ := newHistoryStore(t)
		path := filepath.Join(store.path, "update.json")
		if err := os.WriteFile(path, []byte(`{"version":1}`), 0640); err != nil {
			t.Fatal(err)
		}
		calls := 0
		store.afterOpenUpdate = func() {
			calls++
			if calls > replacements {
				return
			}
			tmp := filepath.Join(store.path, ".swap")
			if err := os.WriteFile(tmp, []byte(`{"version":1}`), 0640); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, path); err != nil {
				t.Fatal(err)
			}
		}
		return store, &calls
	}
	t.Run("[AC-066] replaced once between open and check: read again, admitted", func(t *testing.T) {
		store, calls := setup(t, 1)
		if err := store.CheckRunLimit(historyNow, 12); err != nil {
			t.Fatalf("CheckRunLimit = %v; one replacement must not refuse", err)
		}
		if *calls != 2 {
			t.Errorf("update.json was opened %d times, want 2", *calls)
		}
	})
	t.Run("[AC-066] replaced twice: exactly one more try, then refused", func(t *testing.T) {
		store, calls := setup(t, 2)
		err := store.CheckRunLimit(historyNow, 12)
		if err == nil || !strings.Contains(err.Error(), "replaced while it was read") {
			t.Fatalf("CheckRunLimit = %v; want a refusal after the second replacement", err)
		}
		if *calls != 2 {
			t.Errorf("update.json was opened %d times, want exactly 2", *calls)
		}
	})
	t.Run("[AC-066] any other fault still refuses at once, with no second try", func(t *testing.T) {
		store, calls := setup(t, 0)
		if err := os.Chmod(filepath.Join(store.path, "update.json"), 0666); err != nil {
			t.Fatal(err)
		}
		if err := store.CheckRunLimit(historyNow, 12); err == nil {
			t.Fatal("a writable update.json was accepted")
		}
		if *calls != 1 {
			t.Errorf("update.json was opened %d times, want 1", *calls)
		}
	})
	t.Run("[AC-066] Begin takes the same path", func(t *testing.T) {
		store, _ := setup(t, 1)
		if err := store.Begin(beginRecord(300, historyNow)); err != nil {
			t.Fatalf("Begin = %v; one replacement must not refuse", err)
		}
	})
}
