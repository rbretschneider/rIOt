//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// PATCH-DASH-001 AD-007: reading and putting back the two list times that the
// agent takes its list age from.

// listAgeTree is a lists directory and a periodic directory in a temp dir,
// owned by the user running the test.
type listAgeTree struct {
	files listAgeFiles
	stamp string
}

func newListAgeTree(t *testing.T, withStamp bool) listAgeTree {
	t.Helper()
	root := t.TempDir()
	lists, periodic := filepath.Join(root, "lists"), filepath.Join(root, "periodic")
	for _, dir := range []string{lists, periodic} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tree := listAgeTree{
		files: listAgeFiles{listsDir: lists, stampDir: periodic, stampName: aptSuccessStampName, owner: uint32(os.Getuid())},
		stamp: filepath.Join(periodic, aptSuccessStampName),
	}
	if withStamp {
		if err := os.WriteFile(tree.stamp, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

func setMtime(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func mtimeOf(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

// sameMoment compares to the microsecond, which is what futimes can set.
func sameMoment(a, b time.Time) bool {
	return a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond))
}

var (
	earlier = time.Date(2026, 10, 16, 3, 4, 5, 678_000_000, time.UTC)
	later   = time.Date(2026, 12, 15, 6, 7, 8, 910_000_000, time.UTC)
)

func TestListAge_PD_AC067_ReadsBothTimes(t *testing.T) {
	tree := newListAgeTree(t, true)
	setMtime(t, tree.files.listsDir, earlier)
	setMtime(t, tree.stamp, later)
	age, err := tree.files.read()
	if err != nil {
		t.Fatalf("[AC-067] read failed: %v", err)
	}
	if !sameMoment(age.Dir, earlier) || !sameMoment(age.Stamp, later) || !age.StampExists {
		t.Errorf("[AC-067] read %+v, want dir %v, stamp %v, stamp present", age, earlier, later)
	}
}

func TestListAge_PD_AC067_MissingStampIsNotAnError(t *testing.T) {
	tree := newListAgeTree(t, false)
	setMtime(t, tree.files.listsDir, earlier)
	age, err := tree.files.read()
	if err != nil {
		t.Fatalf("[AC-067] a host without apt's success stamp must be readable: %v", err)
	}
	if age.StampExists || !age.Stamp.IsZero() || !sameMoment(age.Dir, earlier) {
		t.Errorf("[AC-067] read %+v, want only the directory time %v", age, earlier)
	}

	if err = os.Remove(tree.files.stampDir); err != nil {
		t.Fatal(err)
	}
	if _, err = tree.files.read(); err != nil {
		t.Errorf("[AC-067] a host without the periodic directory must be readable: %v", err)
	}
}

func TestListAge_PD_AC067_RestorePutsBothTimesBack(t *testing.T) {
	tree := newListAgeTree(t, true)
	setMtime(t, tree.files.listsDir, earlier)
	setMtime(t, tree.stamp, earlier.Add(time.Hour))
	before, err := tree.files.read()
	if err != nil {
		t.Fatal(err)
	}
	// What a failed apt-get update does: both times move to now.
	setMtime(t, tree.files.listsDir, later)
	setMtime(t, tree.stamp, later)

	if err = tree.files.restore(before); err != nil {
		t.Fatalf("[AC-067] restore failed: %v", err)
	}
	if got := mtimeOf(t, tree.files.listsDir); !sameMoment(got, before.Dir) {
		t.Errorf("[AC-067][C10] lists directory time = %v, want %v", got, before.Dir)
	}
	if got := mtimeOf(t, tree.stamp); !sameMoment(got, before.Stamp) {
		t.Errorf("[AC-067][C10] success stamp time = %v, want %v", got, before.Stamp)
	}
}

func TestListAge_PD_AC067_StampThatDidNotExistGetsTheEarlierDirectoryTime(t *testing.T) {
	tree := newListAgeTree(t, false)
	setMtime(t, tree.files.listsDir, earlier)
	before, err := tree.files.read()
	if err != nil {
		t.Fatal(err)
	}
	// apt's success hook created the stamp, and the update moved the directory.
	if err = os.WriteFile(tree.stamp, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	setMtime(t, tree.stamp, later)
	setMtime(t, tree.files.listsDir, later)

	if err = tree.files.restore(before); err != nil {
		t.Fatalf("[AC-067] restore failed: %v", err)
	}
	if got := mtimeOf(t, tree.stamp); !sameMoment(got, earlier) {
		t.Errorf("[AC-067][C10] new stamp time = %v, want the earlier directory time %v", got, earlier)
	}
	if got := mtimeOf(t, tree.files.listsDir); !sameMoment(got, earlier) {
		t.Errorf("[AC-067][C10] lists directory time = %v, want %v", got, earlier)
	}
}

func TestListAge_PD_AC067_RestoreNeverCreatesAStamp(t *testing.T) {
	tree := newListAgeTree(t, false)
	setMtime(t, tree.files.listsDir, earlier)
	if err := tree.files.restore(maintenance.ListAge{Dir: earlier}); err != nil {
		t.Fatalf("[AC-067] restore failed: %v", err)
	}
	if _, err := os.Lstat(tree.stamp); !os.IsNotExist(err) {
		t.Errorf("[AC-067] restore created the success stamp (Lstat error %v)", err)
	}
}

func TestListAge_PD_AC067_RefusesLinksAndLeavesTargetsAlone(t *testing.T) {
	setup := func(t *testing.T) (tree listAgeTree, victim string) {
		tree = newListAgeTree(t, true)
		victim = filepath.Join(t.TempDir(), "victim")
		if err := os.Mkdir(victim, 0o755); err != nil {
			t.Fatal(err)
		}
		setMtime(t, victim, earlier)
		return tree, victim
	}
	t.Run("lists directory is a link", func(t *testing.T) {
		tree, victim := setup(t)
		if err := os.Remove(tree.files.listsDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, tree.files.listsDir); err != nil {
			t.Fatal(err)
		}
		if _, err := tree.files.read(); err == nil {
			t.Error("[AC-067] read followed a link in place of the lists directory")
		}
		if err := tree.files.restore(maintenance.ListAge{Dir: later}); err == nil {
			t.Error("[AC-067] restore followed a link in place of the lists directory")
		}
		if got := mtimeOf(t, victim); !sameMoment(got, earlier) {
			t.Errorf("[AC-067] the link target was touched: %v", got)
		}
	})
	t.Run("periodic directory is a link", func(t *testing.T) {
		tree, victim := setup(t)
		if err := os.RemoveAll(tree.files.stampDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, tree.files.stampDir); err != nil {
			t.Fatal(err)
		}
		if _, err := tree.files.read(); err == nil {
			t.Error("[AC-067] read followed a link in place of the periodic directory")
		}
		if got := mtimeOf(t, victim); !sameMoment(got, earlier) {
			t.Errorf("[AC-067] the link target was touched: %v", got)
		}
	})
	t.Run("stamp is a link", func(t *testing.T) {
		tree, _ := setup(t)
		target := filepath.Join(t.TempDir(), "target")
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		setMtime(t, target, earlier)
		if err := os.Remove(tree.stamp); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, tree.stamp); err != nil {
			t.Fatal(err)
		}
		if _, err := tree.files.read(); err == nil {
			t.Error("[AC-067] read followed a link in place of the stamp")
		}
		if err := tree.files.restore(maintenance.ListAge{Dir: later, Stamp: later, StampExists: true}); err == nil {
			t.Error("[AC-067] restore followed a link in place of the stamp")
		}
		if got := mtimeOf(t, target); !sameMoment(got, earlier) {
			t.Errorf("[AC-067] the link target was touched: %v", got)
		}
	})
}

func TestListAge_PD_AC067_RefusesWrongOwnerAndWrongKind(t *testing.T) {
	tree := newListAgeTree(t, true)
	wrong := tree.files
	wrong.owner++
	if _, err := wrong.read(); err == nil {
		t.Error("[AC-067] read accepted a lists directory with an unexpected owner")
	}
	if err := wrong.restore(maintenance.ListAge{Dir: earlier}); err == nil {
		t.Error("[AC-067] restore accepted a lists directory with an unexpected owner")
	}

	if err := os.Remove(tree.stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(tree.stamp, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := tree.files.read(); err == nil {
		t.Error("[AC-067] read accepted a directory in place of the stamp file")
	}

	missing := tree.files
	missing.listsDir = filepath.Join(t.TempDir(), "missing")
	if _, err := missing.read(); err == nil {
		t.Error("[AC-067] read accepted a missing lists directory")
	}
}

func TestWireListAge_PD_AC067_WiresTheStampAndBothSeams(t *testing.T) {
	var w maintenance.Worker
	wireListAge(&w)
	if w.TouchLists == nil || w.ListTimes == nil || w.RestoreListTimes == nil {
		t.Errorf("[AC-067] production list-age wiring incomplete: stamp %v, read %v, restore %v", w.TouchLists != nil, w.ListTimes != nil, w.RestoreListTimes != nil)
	}
}
