//go:build linux && aptfixture

package planrun

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The apt world of the real-apt fixtures of the Security only worker (PATCH-DASH-001
// slice 9). It is a trimmed copy of the world of the plan library's own fixtures
// (internal/maintenance/aptplan_fixture_linux_test.go): synthetic packages, two
// file: repositories (a main one and a security one), no network. Package names
// are synthetic; zfs-dkms stands for the kernel class, which the real
// classifier knows by its name. The tests change /etc/apt and package state, so
// they run only in a disposable Debian container as root:
//
//	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -tags aptfixture ./internal/maintenance/planrun
//	docker run --rm --network none -e RIOT_APT_FIXTURE=1 -v ...:/t:ro debian:trixie-slim /t/planrun.test -test.run '^TestApt_'

const (
	worldSourcesFile = "/etc/apt/sources.list.d/riot-s9.list"
	worldMainRepo    = "/srv/riot-s9-main"
	worldSecRepo     = "/srv/riot-s9-sec"
	worldDpkgConf    = "/etc/dpkg/dpkg.cfg.d/riot-s9-fast"
	worldPrefsFile   = "/etc/apt/preferences.d/riot-s9.pref"
)

func requireDisposableContainer(t *testing.T) {
	t.Helper()
	if os.Getenv("RIOT_APT_FIXTURE") != "1" {
		t.Skip("RIOT_APT_FIXTURE=1 is required: this test changes /etc/apt and package state")
	}
	if os.Geteuid() != 0 {
		t.Skip("the apt fixture needs root")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("the apt fixture runs only inside a disposable Docker container")
	}
}

type aptWorld struct {
	t    *testing.T
	debs string
}

type offer struct {
	name, version, arch string
	repo                string
	// postinst, if set, is the maintainer script of the package.
	postinst string
}

var (
	debCacheOnce sync.Once
	debCacheDir  string
	debCacheErr  error
)

func sharedDebDir() (string, error) {
	debCacheOnce.Do(func() { debCacheDir, debCacheErr = os.MkdirTemp("", "riot-s9-debs-") })
	return debCacheDir, debCacheErr
}

// newAptWorld installs version 1 of sec-a, plain-b, zfs-dkms, grub-fix and shim-fix,
// and publishes version 2 of all of them in the main repository and of sec-a,
// zfs-dkms and grub-fix in the security repository.
func newAptWorld(t *testing.T) *aptWorld {
	t.Helper()
	requireDisposableContainer(t)
	w := &aptWorld{t: t, debs: t.TempDir()}
	if err := os.WriteFile(worldDpkgConf, []byte("force-unsafe-io\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	native := strings.TrimSpace(w.run("dpkg", "--print-architecture"))
	entries, _ := os.ReadDir("/etc/apt/sources.list.d")
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "riot-") {
			if err := os.Rename(filepath.Join("/etc/apt/sources.list.d", e.Name()), filepath.Join(w.debs, "saved-"+e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := os.Stat("/etc/apt/sources.list"); err == nil {
		if err := os.Rename("/etc/apt/sources.list", filepath.Join(w.debs, "saved-sources.list")); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(w.cleanup)

	installed := []offer{{"sec-a", "1", "all", "", ""}, {"plain-b", "1", "all", "", ""}, {"zfs-dkms", "1", "all", "", ""},
		{"grub-fix", "1", "all", "", ""}, {"shim-fix", "1", "all", "", ""}}
	var v1 []string
	for _, p := range installed {
		v1 = append(v1, w.build(p))
	}
	w.run("dpkg", append([]string{"-i", "--force-architecture"}, v1...)...)

	main := []offer{{"plain-b", "2", "all", "main", ""}, {"zfs-dkms", "2", "all", "main", ""}, {"grub-fix", "2", "all", "main", ""}, {"shim-fix", "2", "all", "main", ""}}
	sec := []offer{{"sec-a", "2", "all", "sec", ""}, {"zfs-dkms", "2", "all", "sec", ""}, {"grub-fix", "2", "all", "sec", ""}}
	codename := w.codename()
	w.publish(worldMainRepo, "Debian", "Debian", "stable", codename, native, main)
	w.publish(worldSecRepo, "Debian", "Debian-Security", "stable-security", codename+"-security", native, sec)
	text := "deb [trusted=yes] file:" + worldMainRepo + " ./\ndeb [trusted=yes] file:" + worldSecRepo + " ./\n"
	if err := os.WriteFile(worldSourcesFile, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
	return w
}

func (w *aptWorld) codename() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		w.t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "VERSION_CODENAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	w.t.Fatal("no VERSION_CODENAME in /etc/os-release")
	return ""
}

func (w *aptWorld) run(name string, args ...string) string {
	w.t.Helper()
	out, err := w.try(name, args...)
	if err != nil {
		w.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return out
}

func (w *aptWorld) try(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *aptWorld) build(p offer) string {
	w.t.Helper()
	cached, err := sharedDebDir()
	if err != nil {
		w.t.Fatal(err)
	}
	key := fmt.Sprintf("%s_%s_%s_%s_%x.deb", p.name, p.version, p.arch, p.repo, sha256.Sum256([]byte(p.postinst)))
	if _, err := os.Stat(filepath.Join(cached, key)); err == nil {
		return filepath.Join(cached, key)
	}
	dir := filepath.Join(w.debs, fmt.Sprintf("src-%s-%s-%s-%s", p.name, p.version, p.arch, p.repo))
	if err := os.MkdirAll(filepath.Join(dir, "DEBIAN"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	control := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nMaintainer: rIOt fixture <fixture@example.invalid>\nDescription: disposable fixture\n", p.name, p.version, p.arch)
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
		w.t.Fatal(err)
	}
	if p.postinst != "" {
		if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "postinst"), []byte(p.postinst), 0o755); err != nil {
			w.t.Fatal(err)
		}
	}
	if p.repo != "" {
		marker := filepath.Join(dir, "usr", "share", "riot-s9")
		if err := os.MkdirAll(marker, 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(marker, p.name+".origin"), []byte(p.repo+"\n"), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	deb := dir + ".deb"
	w.run("dpkg-deb", "--build", "--root-owner-group", dir, deb)
	data, err := os.ReadFile(deb)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cached, key), data, 0o644); err != nil {
		w.t.Fatal(err)
	}
	return filepath.Join(cached, key)
}

func (w *aptWorld) publish(repo, origin, label, suite, codename, native string, pkgs []offer) {
	w.t.Helper()
	_ = os.RemoveAll(repo)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		w.t.Fatal(err)
	}
	var packages strings.Builder
	for _, p := range pkgs {
		deb := w.build(p)
		base := filepath.Base(deb)
		data, err := os.ReadFile(deb)
		if err != nil {
			w.t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(repo, base), data, 0o644); err != nil {
			w.t.Fatal(err)
		}
		sum := strings.Fields(w.run("sha256sum", deb))[0]
		fmt.Fprintf(&packages, "%sFilename: ./%s\nSize: %d\nSHA256: %s\n\n", w.run("dpkg-deb", "-f", deb), base, len(data), sum)
	}
	if err := os.WriteFile(filepath.Join(repo, "Packages"), []byte(packages.String()), 0o644); err != nil {
		w.t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(packages.String())))
	release := fmt.Sprintf("Origin: %s\nLabel: %s\nSuite: %s\nCodename: %s\nDate: Thu, 01 Jan 2026 00:00:00 UTC\nArchitectures: all %s\nSHA256:\n %s %d Packages\n",
		origin, label, suite, codename, native, sum, packages.Len())
	if err := os.WriteFile(filepath.Join(repo, "Release"), []byte(release), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *aptWorld) cleanup() {
	_ = os.Remove(worldSourcesFile)
	_ = os.Remove(worldPrefsFile)
	_ = os.Remove("/var/lib/dpkg/updates/0001")
	for _, name := range []string{"grub-fix", "shim-fix", "sec-a", "plain-b", "zfs-dkms", "slow-a"} {
		_, _ = w.try("dpkg", "--purge", "--force-all", name)
	}
	_ = os.RemoveAll(worldMainRepo)
	_ = os.RemoveAll(worldSecRepo)
	_ = os.Remove("/var/lib/apt/extended_states")
	_ = os.Remove(worldDpkgConf)
	_ = os.Remove(slowSkipFile)
	_ = os.Remove(slowStartedFile)
	entries, _ := os.ReadDir(w.debs)
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == "saved-sources.list":
			_ = os.Rename(filepath.Join(w.debs, name), "/etc/apt/sources.list")
		case strings.HasPrefix(name, "saved-"):
			_ = os.Rename(filepath.Join(w.debs, name), filepath.Join("/etc/apt/sources.list.d", strings.TrimPrefix(name, "saved-")))
		}
	}
	lists, _ := filepath.Glob("/var/lib/apt/lists/*_*")
	for _, p := range lists {
		_ = os.Remove(p)
	}
}

// version is the installed version of a package, "" when it is not installed.
func (w *aptWorld) version(name string) string {
	out, err := w.try("dpkg-query", "-W", "-f=${Version}", name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// healthy is what a run must leave behind whatever happened to it: no unfinished
// package, no complaint from dpkg's audit, an empty journal and a consistent apt.
func (w *aptWorld) healthy() error {
	if out, err := w.try("dpkg", "--audit"); err != nil || strings.TrimSpace(out) != "" {
		return fmt.Errorf("dpkg --audit: %v %q", err, out)
	}
	if out, err := w.try("apt-get", "-o", "Debug::NoLocking=true", "check"); err != nil {
		return fmt.Errorf("apt-get check: %v %q", err, out)
	}
	if entries, _ := os.ReadDir("/var/lib/dpkg/updates"); len(entries) > 0 {
		return fmt.Errorf("dpkg's journal holds %d entries", len(entries))
	}
	return nil
}

// slowSkipFile makes the postinst of slow-a return at once. Without it the script
// sleeps for slowSeconds, long enough for a test to stop the install while dpkg runs it.
const (
	slowSkipFile = "/var/tmp/riot-s9-skip-slow"
	slowSeconds  = 25
)

// slowStartedFile is written by the postinst when it starts, so that a test stops the
// install when dpkg is inside the script and not after a guess of a delay.
const slowStartedFile = "/var/tmp/riot-s9-slow-started"

const slowPostinst = "#!/bin/sh\nif [ -e " + slowSkipFile + " ]; then exit 0; fi\necho started > " + slowStartedFile + "\nsleep 25\nexit 0\n"

// addSlow installs slow-a 1 and makes slow-a 2, whose postinst sleeps, the only
// package the security repository offers. Security only then has exactly one target
// and its install takes slowSeconds.
func (w *aptWorld) addSlow() {
	w.t.Helper()
	native := strings.TrimSpace(w.run("dpkg", "--print-architecture"))
	w.run("dpkg", "-i", "--force-architecture", w.build(offer{"slow-a", "1", "all", "", ""}))
	w.publish(worldSecRepo, "Debian", "Debian-Security", "stable-security", w.codename()+"-security", native,
		[]offer{{"slow-a", "2", "all", "sec", slowPostinst}})
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
}

// aliveProcesses names the processes of the package tools and of the scripts they
// run that are still alive, from /proc.
func aliveProcesses() []string {
	var out []string
	entries, _ := os.ReadDir("/proc")
	self := fmt.Sprint(os.Getpid())
	for _, e := range entries {
		if e.Name() == self || e.Name() == "" || e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		switch name {
		case "dpkg", "apt-get", "apt", "sleep", "postinst":
			stat, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
			if strings.Contains(string(stat), ") Z ") {
				continue // a zombie is gone; only its parent has not collected it
			}
			out = append(out, name+" "+e.Name())
		}
	}
	return out
}
