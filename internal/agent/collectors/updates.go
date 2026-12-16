package collectors

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/extraupd"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Default apt reboot-required marker paths (PATCH-GATE FR-017).
const (
	defaultRebootRequiredPath     = "/var/run/reboot-required"
	defaultRebootRequiredPkgsPath = "/var/run/reboot-required.pkgs"
)

type UpdatesCollector struct {
	// holdMgr enforces OS-level reboot-class holds; wired via
	// Registry.SetHoldManager. Nil in tests that don't exercise holds.
	holdMgr *HoldManager

	// Test injection points (ADD Implementation Note #2).
	exitRun                exitRunner // dnf needs-restarting exit-code runner; nil = real exec
	rebootRequiredPath     string     // apt marker file override
	rebootRequiredPkgsPath string     // apt package-list file override

	// PATCH-FLOW-001 seams; the zero values mean production ("/" roots, wall clock).
	kernelRoot string           // root for /boot and /proc kernel comparison
	aptRoot    string           // root for /etc/apt and /var/lib/apt freshness
	listsNow   func() time.Time // clock for the freshness clock-skew guard

	// extraFS overrides the extra-updater detection view. Tests set it to a
	// fixture view that trusts the test user's flags; nil is the real root, or a
	// root-trusting view of kernelRoot (DIETPI-PATH-001 FR-011).
	extraFS extraupd.FS

	// runOut runs the two package-check commands whose exit status and output
	// decide check_failed (PATCH-DASH-001 AD-010); nil is the real exec.
	runOut outRunner
}

// outRunner runs a command with extra environment entries and reports what it
// wrote to stdout and its exit code. err is non-nil only when the command could
// not run at all or the context ended.
type outRunner func(ctx context.Context, env []string, name string, args ...string) (stdout []byte, exitCode int, err error)

func defaultOutRunner(ctx context.Context, env []string, name string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	if err == nil {
		return out, 0, nil
	}
	if ctx.Err() != nil {
		return out, -1, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, exitErr.ExitCode(), nil
	}
	return nil, -1, err
}

// runStdout runs a package-check command through the test seam or the real exec.
func (c *UpdatesCollector) runStdout(ctx context.Context, env []string, name string, args ...string) ([]byte, int, error) {
	if c.runOut != nil {
		return c.runOut(ctx, env, name, args...)
	}
	return defaultOutRunner(ctx, env, name, args...)
}

// clock is the collector's time source: the listsNow seam, or the wall clock.
func (c *UpdatesCollector) clock() time.Time {
	if c.listsNow != nil {
		return c.listsNow()
	}
	return time.Now()
}

// exitRunner runs a command and reports its exit code. err is non-nil only
// when the command could not run at all (missing binary, context error).
type exitRunner func(ctx context.Context, name string, args ...string) (int, error)

func defaultExitRunner(ctx context.Context, name string, args ...string) (int, error) {
	err := exec.CommandContext(ctx, name, args...).Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (c *UpdatesCollector) Name() string { return "updates" }

func (c *UpdatesCollector) Collect(ctx context.Context) (interface{}, error) {
	info := &models.UpdateInfo{}

	if runtime.GOOS != "linux" {
		return info, nil
	}

	// Detect package manager
	if _, err := exec.LookPath("apt"); err == nil {
		info.PackageManager = "apt"
		c.collectAPT(ctx, info)
		info.ReleaseUpgrade = defaultReleaseChecker.Check(ctx)
	} else if _, err := exec.LookPath("dnf"); err == nil {
		info.PackageManager = "dnf"
		c.collectDNF(ctx, info)
		info.ReleaseUpgrade = &models.ReleaseUpgrade{Status: models.FactStatusUnavailable}
	} else if _, err := exec.LookPath("pacman"); err == nil {
		info.PackageManager = "pacman"
	} else if _, err := exec.LookPath("apk"); err == nil {
		info.PackageManager = "apk"
	}

	// Platform updaters outside the package manager (EXTRA-UPD-001). They ride
	// the existing updates collector, so no collector.enabled change is needed.
	info.ExtraUpdaters = c.detectExtraUpdaters(ctx)

	// The same limits the server applies on ingest (PATCH-DASH-001 AD-011).
	// Classification and counts above saw every row; only what is sent is cut.
	keepSecurityRows(info)
	info.LimitReported()

	return info, nil
}

// extraRootFS is the filesystem view extra-updater detection reads: the real
// root, or a fixture tree when a test sets the root.
func extraRootFS(root string) extraupd.FS {
	if root == "" {
		return extraupd.OSRoot()
	}
	return extraupd.DirFS(root)
}

// detectExtraUpdaters reports every present extra updater, at most eight. It
// reads files only and never starts a process (FR-003). The kernel root seam
// doubles as its root, so one fixture tree serves both.
func (c *UpdatesCollector) detectExtraUpdaters(ctx context.Context) []models.ExtraUpdater {
	if c.extraFS != nil {
		return extraupd.DetectAll(ctx, c.extraFS)
	}
	return extraupd.DetectAll(ctx, extraRootFS(c.kernelRoot))
}

// keepSecurityRows moves the security rows to the front when the report holds
// more rows than may be sent, so the cut never drops one for an ordinary
// update. Within both groups the order stays; a shorter list is not touched.
func keepSecurityRows(info *models.UpdateInfo) {
	if len(info.Updates) <= models.MaxUpdateRows {
		return
	}
	sort.SliceStable(info.Updates, func(i, j int) bool {
		return info.Updates[i].IsSecurity && !info.Updates[j].IsSecurity
	})
}

func (c *UpdatesCollector) collectAPT(ctx context.Context, info *models.UpdateInfo) {
	// Detect unattended-upgrades
	if out, code, err := c.runStdout(ctx, nil, "dpkg-query", "-W", "-f=${Status}", "unattended-upgrades"); err == nil && code == 0 {
		if strings.Contains(string(out), "install ok installed") {
			info.UnattendedUpgrades = true
		}
	}

	// Count installed packages; the parsed names also feed hold
	// reconciliation (NFR-004 — no extra package-manager invocation).
	var installedNames []string
	out, code, err := c.runStdout(ctx, nil, "dpkg", "--get-selections")
	if err == nil && code != 0 {
		err = fmt.Errorf("dpkg --get-selections exited %d", code)
	}
	if err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		info.TotalInstalled = len(lines)
		installedNames = parseDpkgSelections(string(out))
	}
	c.collectAptHolds(info, string(out), err)

	c.reconcileHolds(ctx, info, "apt", installedNames)

	if hasInstalledPackage(installedNames, proxmoxManagerPackage) {
		info.Platform = models.PlatformProxmoxVE
	}

	// Check for updates (requires apt update to have been run). The command is
	// the one this collector always ran; only the locale is fixed, so the parser
	// reads English text. It takes no lock and needs no root.
	out, code, err = c.runStdout(ctx, []string{"LC_ALL=C"}, "apt", "list", "--upgradable")
	if err != nil || code != 0 {
		// A failed check is not zero updates (PATCH-DASH-001 AD-010, AC-003).
		info.CheckFailed = true
		slog.Debug("updates: apt list --upgradable failed", "exit_code", code, "error", err)
	} else {
		parseAptUpgradable(string(out), info)
	}

	classifyUpdates(info)
	c.applyListsFreshness(info)
	c.detectRebootRequiredAPT(info)
}

// proxmoxManagerPackage is the package whose presence marks a Proxmox VE host
// (PATCH-DASH-001 AD-010).
const proxmoxManagerPackage = "pve-manager"

// hasInstalledPackage reports whether name is among the installed package names.
func hasInstalledPackage(installed []string, name string) bool {
	for _, have := range installed {
		if have == name {
			return true
		}
	}
	return false
}

// upgradableFromMarker precedes the installed version in an `apt list
// --upgradable` line when run with LC_ALL=C.
const upgradableFromMarker = "[upgradable from: "

// parseAptUpgradable counts and lists the entries of `apt list --upgradable`
// output (LC_ALL=C) into info. The raw list is reported even when the package
// lists are stale (PATCH-FLOW-001 FR-032). A row gains the installed version,
// the suite text and whether it is a security suite (PATCH-DASH-001 AD-010).
func parseAptUpgradable(output string, info *models.UpdateInfo) {
	for _, line := range strings.Split(output, "\n") {
		row, ok := parseAptUpgradableLine(line)
		if !ok {
			continue
		}
		info.PendingUpdates++
		info.Updates = append(info.Updates, row)
		if row.IsSecurity {
			info.PendingSecurityCount++
		}
	}
}

// parseAptUpgradableLine reads one line of the form
// `name/suite[,suite...] newver arch [upgradable from: oldver]`. Lines that are
// not package rows ("Listing...", notes) report false. A value that cannot be
// determined stays empty, never "no": an unknown or empty suite gives no source
// and no security flag, and a missing "upgradable from" gives no current version.
func parseAptUpgradableLine(line string) (models.PendingUpdate, bool) {
	line = strings.TrimSpace(line)
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return models.PendingUpdate{}, false
	}
	name, suites, found := strings.Cut(fields[0], "/")
	if !found || name == "" {
		return models.PendingUpdate{}, false
	}
	row := models.PendingUpdate{Name: name, NewVer: fields[1]}
	if _, after, ok := strings.Cut(line, upgradableFromMarker); ok {
		if current, _, closed := strings.Cut(after, "]"); closed {
			if current = strings.TrimSpace(current); current != "" && !strings.ContainsAny(current, " \t") {
				row.CurrentVer = current
			}
		}
	}
	row.Source, row.Security = aptSourceAndSecurity(suites)
	row.IsSecurity = row.Security == models.SecurityYes
	return row, true
}

// aptSourceAndSecurity maps the suite text of a row, which lists several suites
// separated by commas when one package version is offered by several archives,
// to the source and the security flag. Security is "yes" when any suite is a
// security suite (its name ends in "-security"), "no" when every suite is known
// and none is, and empty when a suite is unknown or missing. A security suite
// next to an unknown one still proves "yes"; "no" would need every suite known.
func aptSourceAndSecurity(suites string) (source, security string) {
	known, unknown, secure := 0, 0, false
	for _, suite := range strings.Split(suites, ",") {
		switch suite {
		case "":
		case "unknown":
			unknown++
		default:
			known++
			secure = secure || strings.HasSuffix(suite, "-security")
		}
	}
	switch {
	case secure:
		return suites, models.SecurityYes
	case known == 0 || unknown > 0:
		return "", ""
	}
	return suites, models.SecurityNo
}

func (c *UpdatesCollector) collectDNF(ctx context.Context, info *models.UpdateInfo) {
	// Installed names (not name-version-release) so the same invocation
	// feeds both the installed count and hold reconciliation (AD-010).
	var installedNames []string
	out, rpmCode, err := c.runStdout(ctx, nil, "rpm", "-qa", "--qf", "%{NAME}\n")
	if err == nil && rpmCode == 0 {
		installedNames = nonEmptyLines(string(out))
		info.TotalInstalled = len(installedNames)
	}

	c.reconcileHolds(ctx, info, "dnf", installedNames)
	c.collectDnfHolds(info)

	// Get all pending updates with package details.
	// dnf check-update exits 100 when updates are available, 0 when up to date.
	// Any other exit is a failed check, not zero updates (PATCH-DASH-001 AD-010).
	// The rows a failed check did print are still reported, next to check_failed.
	out, code, err := c.runStdout(ctx, nil, "dnf", "check-update", "-q")
	checked := err == nil && (code == 0 || code == 100)
	info.Updates = parseDNFCheck(string(out), checked)
	info.PendingUpdates = len(info.Updates)
	if checked {
		checkedAt := c.clock().UTC()
		info.LastCheckTime = &checkedAt
	} else {
		info.CheckFailed = true
		slog.Debug("updates: dnf check-update failed", "exit_code", code, "error", err)
	}

	// Check for security updates specifically. When this query fails, the check
	// counts as failed: the packages it did print are security updates, and for
	// every other row it is not known, so its security value stays empty.
	secOut, secCode, secErr := c.runStdout(ctx, nil, "dnf", "check-update", "-q", "--security")
	secChecked := secErr == nil && (secCode == 0 || secCode == 100)
	secPkgs := parseDNFCheck(string(secOut), secChecked)
	info.PendingSecurityCount = len(secPkgs)
	secSet := make(map[string]bool, len(secPkgs))
	for _, p := range secPkgs {
		secSet[p.Name] = true
	}
	for i := range info.Updates {
		switch {
		case secSet[info.Updates[i].Name]:
			info.Updates[i].IsSecurity = true
			info.Updates[i].Security = models.SecurityYes
		case secChecked:
			info.Updates[i].Security = models.SecurityNo
		}
	}
	if !secChecked {
		info.CheckFailed = true
		slog.Debug("updates: dnf check-update --security failed", "exit_code", secCode, "error", secErr)
	}

	classifyUpdates(info)
	c.detectRebootRequiredDNF(ctx, info)
}

// managedHolds returns the holds rIOt placed. With no hold manager there are
// none to subtract.
func (c *UpdatesCollector) managedHolds() ([]string, error) {
	if c.holdMgr == nil {
		return nil, nil
	}
	return c.holdMgr.ManagedHolds()
}

// collectAptHolds reports apt holds that rIOt did not place. selectionsErr is
// the error from `dpkg --get-selections`; when it failed the fact is
// unavailable.
func (c *UpdatesCollector) collectAptHolds(info *models.UpdateInfo, selections string, selectionsErr error) {
	if selectionsErr != nil {
		info.OtherHolds = &models.OtherHolds{Status: models.FactStatusUnavailable}
		return
	}
	managed, err := c.managedHolds()
	info.OtherHolds = aptOtherHolds(selections, managed, err)
}

// collectDnfHolds reports dnf excludes and version locks that rIOt did not place.
func (c *UpdatesCollector) collectDnfHolds(info *models.UpdateInfo) {
	managed, err := c.managedHolds()
	if err != nil {
		info.OtherHolds = &models.OtherHolds{Status: models.FactStatusUnavailable}
		return
	}
	info.OtherHolds = dnfOtherHolds(osFactFS, managed)
}

// reconcileHolds runs the per-cycle hold reconciliation (AD-007) and
// reports hold state in telemetry (FR-016, AD-015). A hold failure never
// prevents the rest of the cycle (NFR-005) — Reconcile only WARNs.
func (c *UpdatesCollector) reconcileHolds(ctx context.Context, info *models.UpdateInfo, pm string, installedNames []string) {
	if c.holdMgr == nil {
		return
	}
	c.holdMgr.Reconcile(ctx, pm, installedNames)
	info.HeldPackages = c.holdMgr.HeldPackages()
	info.HoldEnforcement = c.holdMgr.Status()
}

// classifyUpdates classifies every pending update (FR-001), populates the
// previously dead kernel fields (FR-008), and the aggregate reboot-class
// count (FR-009). Pure — shared by the apt and dnf paths.
func classifyUpdates(info *models.UpdateInfo) {
	for i := range info.Updates {
		info.Updates[i].Class = ClassifyPackage(info.Updates[i].Name)
		if info.Updates[i].Class != "" {
			info.PendingRebootClassCount++
		}
	}
	_, version := SelectPrimaryKernel(info.Updates)
	info.PendingKernelUpdate = version != ""
	info.PendingKernelVersion = version
}

// detectRebootRequiredAPT reports whether a reboot is required now: the apt
// reboot-required marker exists (PATCH-GATE FR-017) or the newest installed
// kernel is newer than the running one (PATCH-FLOW-001 FR-002). Stat/read
// errors degrade to false with debug-only logging.
func (c *UpdatesCollector) detectRebootRequiredAPT(info *models.UpdateInfo) {
	if c.detectRebootMarker(info) {
		info.RebootRequired = true
	}
	if newer, installed, running, ok := kernelNewerThanRunning(c.kernelRoot); ok && newer {
		info.RebootRequired = true
		info.RebootRequiredReasons = append(info.RebootRequiredReasons, kernelReason(installed, running))
	}
	// DietPi's own test: a running kernel without its modules directory needs a
	// reboot (EXTRA-UPD-001 FR-016). It is false on every other host.
	if missing, release := extraupd.ModulesMissing(extraRootFS(c.kernelRoot)); missing {
		info.RebootRequired = true
		info.RebootRequiredReasons = append(info.RebootRequiredReasons, extraupd.ModulesMissingReason(release))
	}
}

// kernelReason is the single reason line added when the kernel source fires.
// Both inputs already passed the release charset filter.
func kernelReason(installed, running string) string {
	reason := "kernel " + installed + " installed; running " + running
	if len(reason) > maxKernelReasonLen {
		reason = reason[:maxKernelReasonLen]
	}
	return reason
}

// detectRebootMarker reports whether the apt marker file exists and, when it
// does, appends the deduplicated package reasons from the .pkgs file.
func (c *UpdatesCollector) detectRebootMarker(info *models.UpdateInfo) bool {
	markerPath := c.rebootRequiredPath
	if markerPath == "" {
		markerPath = defaultRebootRequiredPath
	}
	pkgsPath := c.rebootRequiredPkgsPath
	if pkgsPath == "" {
		pkgsPath = defaultRebootRequiredPkgsPath
	}

	if _, err := os.Stat(markerPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Debug("updates: reboot-required stat failed", "path", markerPath, "error", err)
		}
		return false
	}

	data, err := os.ReadFile(pkgsPath)
	if err != nil {
		return true // marker alone is enough; reasons are optional
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line = strings.TrimSpace(line); line != "" && !seen[line] {
			seen[line] = true
			info.RebootRequiredReasons = append(info.RebootRequiredReasons, line)
		}
	}
	return true
}

// detectRebootRequiredDNF maps `dnf needs-restarting -r` exit codes
// (FR-017): exit 1 = reboot required, exit 0 = not required, anything else
// (missing plugin, error) degrades to false with debug-only logging (AC-018
// no-spam requirement). Runs unprivileged — no sudo rule exists for it.
func (c *UpdatesCollector) detectRebootRequiredDNF(ctx context.Context, info *models.UpdateInfo) {
	run := c.exitRun
	if run == nil {
		run = defaultExitRunner
	}
	code, err := run(ctx, "dnf", "needs-restarting", "-r")
	switch {
	case err != nil:
		slog.Debug("updates: dnf needs-restarting unavailable", "error", err)
	case code == 1:
		info.RebootRequired = true
	case code != 0:
		slog.Debug("updates: dnf needs-restarting unexpected exit", "code", code)
	}
}

// parseDNFCheck parses the output of a package check. A failed check may print
// error text between its rows, so only lines of the exact row form count there:
// three fields, name.arch first, a digit in the version. A check that succeeded
// is parsed as before, because dnf wraps a long name onto a line of its own.
func parseDNFCheck(output string, checked bool) []models.PendingUpdate {
	if checked {
		return parseDNFCheckUpdate(output)
	}
	var rows []string
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && strings.LastIndex(f[0], ".") > 0 && !strings.ContainsAny(f[0], ":/") && strings.ContainsAny(f[1], "0123456789") {
			rows = append(rows, line)
		}
	}
	return parseDNFCheckUpdate(strings.Join(rows, "\n"))
}

// parseDNFCheckUpdate parses output from `dnf check-update -q`.
// Each update line has the format: package-name.arch   version   repository
func parseDNFCheckUpdate(output string) []models.PendingUpdate {
	var updates []models.PendingUpdate
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// First field is "name.arch" — strip the arch suffix
		nameArch := fields[0]
		name := nameArch
		if idx := strings.LastIndex(nameArch, "."); idx > 0 {
			name = nameArch[:idx]
		}
		row := models.PendingUpdate{Name: name, NewVer: fields[1]}
		if len(fields) >= 3 {
			row.Source = fields[2] // the repository id
		}
		updates = append(updates, row)
	}
	return updates
}
