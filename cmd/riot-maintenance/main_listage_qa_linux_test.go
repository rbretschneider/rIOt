//go:build linux

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"golang.org/x/sys/unix"
)

// Added by QA Engineer (PATCH-DASH-001 slice 2). Probes the list-age reader and
// restorer with stamps and directories that are not what apt leaves, times far
// from now, and the production wiring that no unit test reached.

// Covers AC-067
func TestListAge_PD_AC067_QA_FifoInPlaceOfTheStampIsRefusedWithoutBlocking(t *testing.T) {
	tree := newListAgeTree(t, false)
	if err := syscall.Mkfifo(tree.stamp, 0o644); err != nil {
		t.Skipf("cannot make a FIFO here: %v", err)
	}
	done := make(chan error, 2)
	go func() { _, err := tree.files.read(); done <- err }()
	go func() {
		done <- tree.files.restore(maintenance.ListAge{Dir: earlier, Stamp: earlier, StampExists: true})
	}()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err == nil {
				t.Error("[AC-067] a FIFO in place of the stamp was accepted")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("[AC-067] opening a FIFO in place of the stamp blocks the helper")
		}
	}
}

// Covers AC-067
func TestListAge_PD_AC067_QA_StampOrPeriodicDirectoryOfAnotherOwnerIsRefused(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing an owner needs root")
	}
	tree := newListAgeTree(t, true)
	other := int(tree.files.owner) + 4242
	if err := os.Chown(tree.stamp, other, -1); err != nil {
		t.Skipf("chown not possible here: %v", err)
	}
	setMtime(t, tree.stamp, earlier)
	if _, err := tree.files.read(); err == nil {
		t.Error("[AC-067] read accepted a stamp owned by another user")
	}
	if err := tree.files.restore(maintenance.ListAge{Dir: later, Stamp: later, StampExists: true}); err == nil {
		t.Error("[AC-067] restore accepted a stamp owned by another user")
	}
	if got := mtimeOf(t, tree.stamp); !sameMoment(got, earlier) {
		t.Errorf("[AC-067] the stamp of another owner was touched: %v", got)
	}

	if err := os.Chown(tree.stamp, int(tree.files.owner), -1); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(tree.files.stampDir, other, -1); err != nil {
		t.Fatal(err)
	}
	if _, err := tree.files.read(); err == nil {
		t.Error("[AC-067] read accepted a periodic directory owned by another user")
	}
}

// Covers AC-067
func TestListAge_PD_AC067_QA_RestoreTriesTheStampWhenTheListsDirectoryIsGone(t *testing.T) {
	tree := newListAgeTree(t, true)
	setMtime(t, tree.stamp, later)
	if err := os.Remove(tree.files.listsDir); err != nil {
		t.Fatal(err)
	}
	if err := tree.files.restore(maintenance.ListAge{Dir: earlier, Stamp: earlier, StampExists: true}); err == nil {
		t.Error("[AC-067] a missing lists directory was reported as restored")
	}
	if got := mtimeOf(t, tree.stamp); !sameMoment(got, earlier) {
		t.Errorf("[AC-067] the stamp was not put back although only the directory failed: %v", got)
	}
}

// Covers AC-067
func TestListAge_PD_AC067_QA_RegularFileInPlaceOfTheListsDirectoryIsRefused(t *testing.T) {
	tree := newListAgeTree(t, true)
	if err := os.Remove(tree.files.listsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tree.files.listsDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tree.files.read(); err == nil {
		t.Error("[AC-067] read accepted a file in place of the lists directory")
	}
	if err := tree.files.restore(maintenance.ListAge{Dir: earlier}); err == nil {
		t.Error("[AC-067] restore accepted a file in place of the lists directory")
	}
}

// Covers AC-067
func TestListAge_PD_AC067_QA_StampRemovedDuringTheRefreshIsNotRecreated(t *testing.T) {
	tree := newListAgeTree(t, true)
	setMtime(t, tree.stamp, earlier)
	before, err := tree.files.read()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(tree.stamp); err != nil {
		t.Fatal(err)
	}
	if err = tree.files.restore(before); err != nil {
		t.Errorf("[AC-067] a stamp that vanished is not an error: %v", err)
	}
	if _, err = os.Lstat(tree.stamp); !os.IsNotExist(err) {
		t.Errorf("[AC-067] restore created a stamp (Lstat error %v)", err)
	}
}

// Times far from now must round-trip: a conversion that overflows would put back
// a garbage time. Covers AC-067
func TestListAge_PD_AC067_QA_FarPastAndFarFutureTimesAreRestoredAsRead(t *testing.T) {
	moments := map[string]time.Time{
		"epoch":       time.Unix(0, 0),
		"before 1970": time.Date(1965, 3, 4, 5, 6, 7, 0, time.UTC),
		"year 2030":   time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	checked := 0
	for name, at := range moments {
		tree := newListAgeTree(t, true)
		// Set the time with a raw timespec: os.Chtimes goes through UnixNano,
		// which overflows beyond the year 2262; these probe times all fit 32 bits too.
		ts := []unix.Timespec{unix.NsecToTimespec(at.UnixNano()), unix.NsecToTimespec(at.UnixNano())}
		if err := unix.UtimesNanoAt(unix.AT_FDCWD, tree.files.listsDir, ts, 0); err != nil {
			t.Logf("%s: this file system cannot hold the time: %v", name, err)
			continue
		}
		if got := time.Unix(mtimeSeconds(t, tree.files.listsDir), 0); !got.Equal(at) {
			t.Logf("%s: this file system stores %v for %v", name, got, at)
			continue
		}
		checked++
		before, err := tree.files.read()
		if err != nil {
			t.Fatalf("%s: read: %v", name, err)
		}
		setMtime(t, tree.files.listsDir, later)
		setMtime(t, tree.stamp, later)
		if err = tree.files.restore(before); err != nil {
			t.Fatalf("%s: restore: %v", name, err)
		}
		got := mtimeOf(t, tree.files.listsDir)
		if diff := got.Sub(at); diff < -time.Microsecond || diff > time.Microsecond {
			t.Errorf("[AC-067] %s: lists directory time %v after restore, want %v", name, got, at)
		}
	}
	if checked == 0 {
		t.Skip("this file system holds none of the probe times")
	}
}

func mtimeSeconds(t *testing.T, path string) int64 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	sec, _ := st.Mtim.Unix()
	return sec
}

// runWith needs root, systemd and the real state directory, so no test can run
// it. The production wiring is therefore pinned by shape: runWith must call
// wireListAge on the worker it builds, or no list age is ever read, restored or
// stamped by the installed helper. Covers AC-067
func TestRunWith_PD_AC067_QA_CallsWireListAgeOnTheWorker(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main_linux.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wired, setsStampDirectly bool
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runWith" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "wireListAge" && len(x.Args) == 1 {
					if u, ok := x.Args[0].(*ast.UnaryExpr); ok && u.Op == token.AND {
						if arg, ok := u.X.(*ast.Ident); ok && arg.Name == "worker" {
							wired = true
						}
					}
				}
			case *ast.KeyValueExpr:
				if id, ok := x.Key.(*ast.Ident); ok && id.Name == "TouchLists" {
					setsStampDirectly = true
				}
			}
			return true
		})
	}
	if !wired {
		t.Error("[AC-067] runWith does not call wireListAge(&worker): the helper would run with no stamp, no read and no restore")
	}
	if setsStampDirectly {
		t.Error("[AC-067] runWith sets TouchLists itself again; wireListAge is the single place")
	}
}

// A FIFO in place of the lists directory must be refused by the open itself:
// without O_DIRECTORY a read-only open of a FIFO blocks the root helper until
// some other process opens it. Covers AC-067
func TestListAge_PD_AC067_QA_FifoInPlaceOfTheListsDirectoryIsRefusedWithoutBlocking(t *testing.T) {
	tree := newListAgeTree(t, true)
	if err := os.Remove(tree.files.listsDir); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(tree.files.listsDir, 0o644); err != nil {
		t.Skipf("cannot make a FIFO here: %v", err)
	}
	done := make(chan error, 2)
	go func() { _, err := tree.files.read(); done <- err }()
	go func() { done <- tree.files.restore(maintenance.ListAge{Dir: earlier}) }()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err == nil {
				t.Error("[AC-067] a FIFO in place of the lists directory was accepted")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("[AC-067] opening a FIFO in place of the lists directory blocks the helper")
		}
	}
}
