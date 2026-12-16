//go:build linux && aptfixture

package maintenance

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The foreign cache parent fixture (PATCH-DASH-001 AD-004, ADD 8.3, C34). The
// stock DietPi setting puts apt's cache below /tmp/apt. The design accepts it
// only if nothing apt reads or writes resolves into that directory; this file
// proves it with a hostile /tmp/apt and an inotify watch.

const dietPiCacheConf = `Dir::Cache "/tmp/apt";
Dir::Cache::archives "/var/cache/apt/archives";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
Acquire::GzipIndexes "true";
`

const (
	foreignUID   = 12345
	cacheTmp     = "/tmp/apt"
	cacheDecoy   = "/tmp/riot-decoy"
	cacheNowhere = "/tmp/riot-nowhere"
)

// inotifyMask covers every way of opening, reading, writing, creating, deleting
// or changing the rights of a path. A look at whether a path exists (stat) is
// none of them and is harmless.
const inotifyMask = unix.IN_ACCESS | unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_CLOSE_WRITE | unix.IN_CLOSE_NOWRITE |
	unix.IN_OPEN | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_CREATE | unix.IN_DELETE | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

type dirWatch struct {
	t     *testing.T
	fd    int
	paths map[int32]string
}

func newDirWatch(t *testing.T) *dirWatch {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatalf("inotify: %v", err)
	}
	w := &dirWatch{t: t, fd: fd, paths: map[int32]string{}}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return w
}

// tree watches dir and every directory below it, without following links.
func (w *dirWatch) tree(dir string) {
	w.t.Helper()
	// Every directory is found first and watched afterwards, so that the walk
	// itself is not seen as an access.
	var dirs []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	for _, d := range dirs {
		w.one(d)
	}
}

func (w *dirWatch) one(path string) {
	w.t.Helper()
	wd, err := unix.InotifyAddWatch(w.fd, path, inotifyMask|unix.IN_DONT_FOLLOW)
	if err != nil {
		w.t.Fatalf("inotify watch %s: %v", path, err)
	}
	w.paths[int32(wd)] = path
}

// events drains the queue and names each event.
func (w *dirWatch) events() []string {
	w.t.Helper()
	var out []string
	buf := make([]byte, 64*1024)
	for {
		n, err := unix.Read(w.fd, buf)
		if err == unix.EAGAIN || (err == nil && n == 0) {
			break
		}
		if err != nil {
			w.t.Fatalf("inotify read: %v", err)
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
			nameBytes := buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+int(ev.Len)]
			name := strings.TrimRight(string(nameBytes), "\x00")
			if ev.Mask&unix.IN_Q_OVERFLOW != 0 {
				out = append(out, "queue overflow")
			} else if ev.Mask&unix.IN_IGNORED == 0 {
				out = append(out, fmt.Sprintf("%s/%s mask=%#x", w.paths[ev.Wd], name, ev.Mask))
			}
			off += unix.SizeofInotifyEvent + int(ev.Len)
		}
	}
	return out
}

// treeSnapshot records names, owners, modes, times and content hashes below dir
// without following links.
func treeSnapshot(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			return err
		}
		line := fmt.Sprintf("%s uid=%d gid=%d mode=%o size=%d mtime=%d.%d", path, st.Uid, st.Gid, st.Mode, st.Size, st.Mtim.Sec, st.Mtim.Nsec)
		if st.Mode&unix.S_IFMT == unix.S_IFREG {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" sha=%x", sha256.Sum256(data))
		}
		out = append(out, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// makeDecoy builds a directory that looks like an apt cache of another user,
// filled with rubbish.
func makeDecoy(t *testing.T, dir string) {
	t.Helper()
	for _, p := range []string{dir, filepath.Join(dir, "archives"), filepath.Join(dir, "archives", "partial")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"pkgcache.bin", "srcpkgcache.bin", "archives/junk.deb", "archives/partial/junk.deb"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("not an apt cache\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, foreignUID, foreignUID)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func removeTmpCache(t *testing.T) {
	t.Helper()
	for _, p := range []string{cacheTmp, cacheDecoy, cacheNowhere} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
}

// cacheParentCase says what /tmp/apt is before the run.
type cacheParentCase struct {
	name  string
	build func(t *testing.T)
	// watched are the directories whose every event is a failure.
	watched []string
}

func lchownT(t *testing.T, path string, uid int) {
	t.Helper()
	if err := os.Lchown(path, uid, uid); err != nil {
		t.Fatal(err)
	}
}

func symlinkT(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

var cacheParentCases = []cacheParentCase{
	{"missing", func(t *testing.T) {}, nil},
	{"link to a root-owned directory", func(t *testing.T) {
		makeDecoy(t, cacheDecoy)
		for _, p := range []string{cacheDecoy} {
			if err := filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Lchown(path, 0, 0)
			}); err != nil {
				t.Fatal(err)
			}
		}
		symlinkT(t, cacheDecoy, cacheTmp)
	}, []string{cacheDecoy}},
	{"foreign link to a foreign directory", func(t *testing.T) {
		makeDecoy(t, cacheDecoy)
		symlinkT(t, cacheDecoy, cacheTmp)
		lchownT(t, cacheTmp, foreignUID)
	}, []string{cacheDecoy}},
	{"dangling link", func(t *testing.T) {
		symlinkT(t, cacheNowhere, cacheTmp)
		lchownT(t, cacheTmp, foreignUID)
	}, nil},
	{"foreign directory", func(t *testing.T) {
		makeDecoy(t, cacheTmp)
	}, []string{cacheTmp}},
}

// aboutTheCache keeps the events that concern /tmp/apt, the decoy or the missing target; apt's
// random temporary files in /tmp are none of them.
func aboutTheCache(events []string) []string {
	var out []string
	for _, e := range events {
		p, _, _ := strings.Cut(e, " mask=")
		if p == "/tmp/apt" || strings.HasPrefix(p, "/tmp/apt/") || strings.HasPrefix(p, cacheDecoy) || strings.HasPrefix(p, cacheNowhere) || e == "queue overflow" {
			out = append(out, e)
		}
	}
	return out
}

// With the stock DietPi cache setting and a hostile /tmp/apt, a whole section run
// and the strict refresh never open, read, write or create anything there (C34).
// The counter-test switches the package cache on and must see apt open it.
func TestApt_PD_AC061_ForeignCacheParentIsNeverOpened(t *testing.T) {
	for _, partial := range []bool{true, false} {
		for _, tc := range cacheParentCases {
			name := tc.name + map[bool]string{true: "/partial present", false: "/partial missing"}[partial]
			t.Run(name, func(t *testing.T) {
				w := newPlanWorld(t, false)
				removeTmpCache(t)
				t.Cleanup(func() { removeTmpCache(t) })
				w.writeConf(dietPiCacheConf)
				if !partial {
					if err := os.RemoveAll("/var/cache/apt/archives/partial"); err != nil {
						t.Fatal(err)
					}
				}
				tc.build(t)
				before := map[string][]string{}
				watch := newDirWatch(t)
				watch.one("/tmp")
				for _, dir := range tc.watched {
					before[dir] = treeSnapshot(t, dir)
					watch.tree(dir)
				}
				// Watching a tree walks it, which the /tmp watch sees; start from silence.
				_ = watch.events()
				// The strict refresh of the new modes, then a whole run.
				refresh := StrictRefreshCommand()
				w.run(refresh.Path, refresh.Args...)
				ctx := context.Background()
				if err := EarlyCheck(ctx, NewLinuxHost(), w.config(t), []string{"plain-b"}); err != nil {
					t.Fatalf("EarlyCheck: %v", err)
				}
				s, fp := w.sectionPlan(t)
				tg, err := s.TargetSelected(ctx, fp, []string{"plain-b"})
				if err != nil {
					t.Fatal(err)
				}
				c, err := s.Prove(ctx, tg)
				if err != nil {
					t.Fatalf("Prove: %v", err)
				}
				d, err := s.Download(ctx, c)
				if err != nil {
					t.Fatalf("Download: %v", err)
				}
				a, err := s.Install(ctx, d)
				if err != nil || !a.Output.Succeeded() {
					t.Fatalf("Install: %v %+v", err, a)
				}
				if _, err := s.Verify(ctx, a); err != nil {
					t.Fatalf("Verify: %v", err)
				}
				if _, err := s.RestoreMarks(ctx, a); err != nil {
					t.Fatalf("RestoreMarks: %v", err)
				}
				about := aboutTheCache(watch.events())
				if len(about) > 0 {
					t.Errorf("[AC-061][C34] apt touched the foreign cache parent: %v", about)
				}
				for dir, snap := range before {
					if got := treeSnapshot(t, dir); strings.Join(got, "\n") != strings.Join(snap, "\n") {
						t.Errorf("[AC-061][C34] %s changed", dir)
					}
				}
			})
		}
	}
}

// The counter-test: with the package cache switched on, apt does open what
// /tmp/apt leads to. It shows that the watch sees what it is meant to see.
func TestApt_PD_AC061_ForeignCacheParentCounterTest(t *testing.T) {
	w := newPlanWorld(t, false)
	removeTmpCache(t)
	t.Cleanup(func() { removeTmpCache(t) })
	w.writeConf(dietPiCacheConf)
	// The image ships a file that empties the package caches and sorts late; a later
	// one turns them on again.
	const cacheOn = "/etc/apt/apt.conf.d/zz-riot-cache-on"
	if err := os.WriteFile(cacheOn, []byte("Dir::Cache::pkgcache \"pkgcache.bin\";\nDir::Cache::srcpkgcache \"srcpkgcache.bin\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(cacheOn) })
	makeDecoy(t, cacheDecoy)
	symlinkT(t, cacheDecoy, cacheTmp)
	watch := newDirWatch(t)
	watch.tree(cacheDecoy)
	w.run("apt-get", "-s", "dist-upgrade")
	if events := aboutTheCache(watch.events()); len(events) == 0 {
		t.Errorf("[AC-061][C34] with the package cache switched on apt did not touch /tmp/apt: the watch sees nothing")
	}
	// The directory rule refuses exactly this configuration.
	out, err := exec.Command(aptConfigPath, "dump").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkAptConfig(PlanOutput{Stdout: string(out)}); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-061][C34] the rule accepted a package cache below /tmp/apt: %v", err)
	}
}
