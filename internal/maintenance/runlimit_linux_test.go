//go:build linux

package maintenance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const validLimitFile = `{"version":1,"max_runs_per_hour":9}` + "\n"

func writeLimitFile(t *testing.T, dir, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "run-limit.json")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunLimit_PD_AC081_FaultMeansSix(t *testing.T) {
	faults := map[string]func(t *testing.T, dir string) string{
		"a symbolic link in place of the file": func(t *testing.T, dir string) string {
			target := writeLimitFile(t, dir, validLimitFile, 0644)
			link := filepath.Join(dir, "link")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			return link
		},
		"a second hard link": func(t *testing.T, dir string) string {
			path := writeLimitFile(t, dir, validLimitFile, 0644)
			if err := os.Link(path, filepath.Join(dir, "other")); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"a foreign owner": func(t *testing.T, dir string) string {
			path := writeLimitFile(t, dir, validLimitFile, 0644)
			if err := os.Chown(path, 1, 1); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"mode 0664": func(t *testing.T, dir string) string { return writeLimitFile(t, dir, validLimitFile, 0664) },
		"mode 0666": func(t *testing.T, dir string) string { return writeLimitFile(t, dir, validLimitFile, 0666) },
		"mode 0646": func(t *testing.T, dir string) string { return writeLimitFile(t, dir, validLimitFile, 0646) },
		"a directory in its place": func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "run-limit.json")
			if err := os.Mkdir(path, 0755); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"a pipe in its place": func(t *testing.T, dir string) string {
			path := filepath.Join(dir, "run-limit.json")
			if err := unix.Mkfifo(path, 0644); err != nil {
				t.Fatal(err)
			}
			return path
		},
		"513 bytes": func(t *testing.T, dir string) string {
			body := `{"version":1,"max_runs_per_hour":9}`
			return writeLimitFile(t, dir, body+strings.Repeat(" ", 513-len(body)), 0644)
		},
		"broken JSON":   func(t *testing.T, dir string) string { return writeLimitFile(t, dir, `{"version":1,`, 0644) },
		"an empty file": func(t *testing.T, dir string) string { return writeLimitFile(t, dir, "", 0644) },
		"a value above 24": func(t *testing.T, dir string) string {
			return writeLimitFile(t, dir, `{"version":1,"max_runs_per_hour":25}`, 0644)
		},
		"a value below 6": func(t *testing.T, dir string) string {
			return writeLimitFile(t, dir, `{"version":1,"max_runs_per_hour":5}`, 0644)
		},
		"an unknown field": func(t *testing.T, dir string) string {
			return writeLimitFile(t, dir, `{"version":1,"max_runs_per_hour":9,"x":1}`, 0644)
		},
		"another version": func(t *testing.T, dir string) string {
			return writeLimitFile(t, dir, `{"version":2,"max_runs_per_hour":9}`, 0644)
		},
		"a link in place of the dir": func(t *testing.T, dir string) string {
			real := filepath.Join(dir, "real")
			if err := os.Mkdir(real, 0755); err != nil {
				t.Fatal(err)
			}
			writeLimitFile(t, real, validLimitFile, 0644)
			if err := os.Symlink(real, filepath.Join(dir, "linked")); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, "linked", "run-limit.json")
		},
		"a group-writable directory above": func(t *testing.T, dir string) string {
			sub := filepath.Join(dir, "sub")
			if err := os.Mkdir(sub, 0775); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(sub, 0775); err != nil {
				t.Fatal(err)
			}
			return writeLimitFile(t, sub, validLimitFile, 0644)
		},
	}
	for name, setup := range faults {
		t.Run("[AC-081] "+name+" means 6", func(t *testing.T) {
			dir := trustedDir(t)
			path := setup(t, dir)
			got := readRunLimitAt(path, 0, true)
			if got.Value != 6 || got.Origin != RunLimitFromFault || got.Fault == nil {
				t.Fatalf("readRunLimitAt = %+v; want value 6, origin fault and a reason", got)
			}
			if !strings.Contains(got.FaultLogLine(), "6 runs per hour apply") {
				t.Errorf("journal line %q does not say that 6 applies", got.FaultLogLine())
			}
		})
	}
	t.Run("[AC-081] a valid file of mode 0644 gives its value, and mode 0600 and 0640 too", func(t *testing.T) {
		for _, mode := range []os.FileMode{0644, 0640, 0600} {
			dir := trustedDir(t)
			path := writeLimitFile(t, dir, validLimitFile, mode)
			if got := readRunLimitAt(path, 0, true); got.Value != 9 || got.Origin != RunLimitFromFile || got.Fault != nil {
				t.Errorf("mode %o: %+v; want 9 from the file", mode, got)
			}
		}
	})
	t.Run("[AC-081] a missing file in an existing directory means 12", func(t *testing.T) {
		dir := trustedDir(t)
		if got := readRunLimitAt(filepath.Join(dir, "run-limit.json"), 0, true); got.Value != 12 || got.Origin != RunLimitFromDefault || got.Fault != nil {
			t.Errorf("%+v; want 12 by default and no fault", got)
		}
	})
	t.Run("[AC-081] a missing directory means 12", func(t *testing.T) {
		dir := trustedDir(t)
		if got := readRunLimitAt(filepath.Join(dir, "absent", "run-limit.json"), 0, true); got.Value != 12 || got.Origin != RunLimitFromDefault || got.Fault != nil {
			t.Errorf("%+v; want 12 by default and no fault", got)
		}
	})
	t.Run("[AC-081] with a fault the sixth run starts and the seventh is refused", func(t *testing.T) {
		dir := trustedDir(t)
		limit := readRunLimitAt(writeLimitFile(t, dir, `{"version":1,"max_runs_per_hour":99}`, 0644), 0, true)
		store, err := openStore(trustedDir(t), os.Getegid())
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		for i := 0; i < 7; i++ {
			err := store.CheckRunLimit(historyNow, limit.Value)
			if i < 6 && err != nil {
				t.Fatalf("run %d was refused with a limit of %d: %v", i+1, limit.Value, err)
			}
			if i == 6 && !errors.Is(err, ErrRunLimit) {
				t.Fatalf("run 7 was admitted with a limit of %d: %v", limit.Value, err)
			}
			if i < 6 {
				writeHistory(t, store, historyOpts{id: i, mode: "full", startedAgo: minutes(10 + i), quiet: true})
			}
		}
	})
	t.Run("[AC-081] a valid file is never rewritten by the reader", func(t *testing.T) {
		dir := trustedDir(t)
		path := writeLimitFile(t, dir, `{"version":1,"max_runs_per_hour":99}`, 0644)
		before, _ := os.Stat(path)
		_ = readRunLimitAt(path, 0, true)
		after, _ := os.Stat(path)
		data, _ := os.ReadFile(path)
		if !before.ModTime().Equal(after.ModTime()) || string(data) != `{"version":1,"max_runs_per_hour":99}` {
			t.Error("the reader changed the file")
		}
	})
}

func TestRunLimit_PD_AC081_UnreadableForAnotherAccount(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a normal account; the CI job that runs the whole suite as a user covers it")
	}
	// /root is closed to every other account, so walking below it is refused by the
	// kernel with a permission error, which is how a mode 0600 file or a closed
	// directory looks to the agent's account.
	got := readRunLimitAt("/root/riot-run-limit-test/run-limit.json", 0, false)
	if got.Origin != RunLimitUnreadable || got.Value != 0 {
		t.Fatalf("readRunLimitAt as a normal account = %+v; want unreadable", got)
	}
}
