package handlers

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer: PATCH-DASH-001 slice 4, AD-011.

// realisticReports are updates sections as agents of the fleet send them: a
// Debian host with security, kernel and held packages, a Proxmox VE host, a
// Fedora (dnf) host, and the near-empty sections of Windows and macOS agents.
func realisticReports(t *testing.T) map[string]string {
	t.Helper()
	checked := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	allow := true
	debian := models.UpdateInfo{
		PackageManager: "apt", TotalInstalled: 612, PendingUpdates: 31, PendingSecurityCount: 4, PendingKernelUpdate: true,
		PendingKernelVersion: "6.12.57+deb13-amd64", PendingRebootClassCount: 2, HeldPackages: []string{"nginx", "postgresql-16"},
		HoldEnforcement: "active", RebootRequired: true, RebootRequiredReasons: []string{"kernel 6.12.48 running, 6.12.57 installed", "libc6"},
		LastCheckTime: &checked, ListsFreshness: models.ListsFresh, AllowPatching: &allow, UnattendedUpgrades: true,
		OtherHolds:     &models.OtherHolds{Status: models.FactStatusOK, Packages: []string{"curl"}, Total: 1},
		ReleaseUpgrade: &models.ReleaseUpgrade{Status: models.FactStatusAvailable, Name: "Debian 14"},
		PatchActions:   models.NewPatchActionList(),
	}
	for i := 0; i < 31; i++ {
		r := models.PendingUpdate{Name: fmt.Sprintf("lib%02d-dev", i), CurrentVer: "1.0-1", NewVer: "1.0-2", Source: "stable", Security: models.SecurityNo}
		switch {
		case i%8 == 3:
			r.Security, r.IsSecurity, r.Source = models.SecurityYes, true, "stable-security"
		case i == 10:
			r.Name, r.Class = "linux-image-6.12.57+deb13-amd64", "kernel"
		case i == 11:
			r.Name, r.Class = "linux-image-amd64", "kernel"
		}
		debian.Updates = append(debian.Updates, r)
	}
	proxmox := debian
	proxmox.Platform = models.PlatformProxmoxVE
	proxmox.Updates = append([]models.PendingUpdate{{Name: "proxmox-kernel-6.8", CurrentVer: "6.8.1", NewVer: "6.8.2", Source: "pve", Security: models.SecurityNo, Class: "kernel"}}, debian.Updates...)
	proxmox.PendingUpdates++
	fedora := models.UpdateInfo{PackageManager: "dnf", TotalInstalled: 900, PendingUpdates: 3, PendingSecurityCount: 1, LastCheckTime: &checked,
		Updates: []models.PendingUpdate{
			{Name: "openssl-libs", NewVer: "3.2.1-2.fc41", Security: models.SecurityYes, IsSecurity: true},
			{Name: "bash", NewVer: "5.2.30-1.fc41", Security: models.SecurityNo},
			{Name: "kernel-core", NewVer: "6.11.5-300.fc41", Security: models.SecurityNo, Class: "kernel"},
		}, PendingKernelUpdate: true, PendingKernelVersion: "6.11.5-300.fc41", PendingRebootClassCount: 1}
	reports := map[string]string{
		"debian":  mustJSON(t, debian),
		"proxmox": mustJSON(t, proxmox),
		"fedora":  mustJSON(t, fedora),
		// The collector returns an empty section on a system that is not Linux.
		"windows": `{"total_installed":0,"pending_updates":0,"pending_security_count":0,"pending_kernel_update":false,"unattended_upgrades":false}`,
		"macos":   `{"total_installed":0,"pending_updates":0,"pending_security_count":0,"pending_kernel_update":false,"unattended_upgrades":false}`,
		// An agent from before this story: no per-row security, no list time.
		"old-agent-debian": `{"package_manager":"apt","total_installed":600,"pending_updates":30,"pending_security_count":7,"pending_kernel_update":false,"unattended_upgrades":true,"lists_freshness":"fresh","updates":[` +
			`{"name":"a","new_ver":"2","is_security":true},{"name":"b","new_ver":"2"},{"name":"c","new_ver":"2","is_security":true}]}`,
	}
	return reports
}

// normalised is the JSON of a section with its package rows sorted by name and
// architecture-agnostic position, so a reorder is not a difference.
func normalised(t *testing.T, u *models.UpdateInfo) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(mustJSON(t, u)), &m))
	if rows, ok := m["updates"].([]interface{}); ok {
		sort.Slice(rows, func(i, j int) bool {
			return fmt.Sprint(rows[i].(map[string]interface{})["name"]) < fmt.Sprint(rows[j].(map[string]interface{})["name"])
		})
	}
	return m
}

// Covers AC-011/AC-004: for realistic reports the cleaning changes nothing that
// the patch badge, scoring, holds, the reboot class gate, extra updaters or the
// alerts read from the section: the stored section equals the section as sent,
// apart from the order of the package rows (security rows first).
func TestUpdatesIngest_PD_AC011_QA_RealisticReportsAreStoredUnchanged(t *testing.T) {
	for name, raw := range realisticReports(t) {
		t.Run(name, func(t *testing.T) {
			var before, after models.UpdateInfo
			require.NoError(t, json.Unmarshal([]byte(raw), &before))
			require.NoError(t, json.Unmarshal([]byte(raw), &after))
			limitUpdatesSection(&after)
			assert.Equal(t, normalised(t, &before), normalised(t, &after), "[AC-011] %s: the cleaning must not change what other features read", name)
		})
	}
}

// Covers AC-011: the order of rows may change, and the change is the one that
// protects security rows. Nothing else moves: the first rows are the security
// rows in their original order, then the others in theirs.
func TestUpdatesIngest_PD_AC011_QA_OnlyTheRowOrderMayChange(t *testing.T) {
	var before, after models.UpdateInfo
	require.NoError(t, json.Unmarshal([]byte(realisticReports(t)["debian"]), &before))
	require.NoError(t, json.Unmarshal([]byte(realisticReports(t)["debian"]), &after))
	limitUpdatesSection(&after)
	seenOther := false
	for _, r := range after.Updates {
		sec := r.Security == models.SecurityYes
		if !sec {
			seenOther = true
		}
		assert.False(t, sec && seenOther, "[AC-011] a security row after a non-security row: %s", r.Name)
	}
	var names []string
	for _, r := range after.Updates {
		if r.Security != models.SecurityYes {
			names = append(names, r.Name)
		}
	}
	var original []string
	for _, r := range before.Updates {
		if r.Security != models.SecurityYes {
			original = append(original, r.Name)
		}
	}
	assert.Equal(t, original, names, "[AC-011] non-security rows keep their order")
}

// Covers AC-011: reasons for a reboot that are longer or more than the bound are
// display text only. The reboot flag, the kernel flag and the class count that
// the gate and alerts decide on are untouched by the cut.
func TestUpdatesIngest_PD_AC011_QA_ReasonCutLeavesTheDecisionFieldsAlone(t *testing.T) {
	var u models.UpdateInfo
	reasons := make([]string, 20)
	for i := range reasons {
		reasons[i] = strings.Repeat("r", 200)
	}
	u = models.UpdateInfo{PackageManager: "apt", RebootRequired: true, RebootRequiredReasons: reasons, PendingKernelUpdate: true, PendingRebootClassCount: 2, PendingUpdates: 5}
	limitUpdatesSection(&u)
	assert.True(t, u.RebootRequired, "[AC-011] the reboot flag is a decision field")
	assert.True(t, u.PendingKernelUpdate)
	assert.Equal(t, 2, u.PendingRebootClassCount)
	assert.Len(t, u.RebootRequiredReasons, maxRebootReasons)
}

// Covers AC-011 (boundary): a count exactly at its bound is kept, one more is cut.
func TestUpdatesIngest_PD_AC011_QA_CountBoundariesAreInclusive(t *testing.T) {
	assert.Equal(t, 10, clampCount(10, 10), "[AC-011] the maximum itself is kept")
	assert.Equal(t, 10, clampCount(11, 10), "[AC-011] one more is cut")
	assert.Equal(t, 0, clampCount(0, 10), "[AC-011] zero is kept")
	assert.Equal(t, 0, clampCount(-1, 10), "[AC-011] one below zero is cut")
}

// Covers AC-011: a section whose total is huge or negative never leaves the
// bounds, and the security count never exceeds the total (a security tile larger
// than the package tile would be a wrong number).
func TestUpdatesIngest_PD_AC011_QA_HostileCountsStayConsistent(t *testing.T) {
	for _, tc := range []struct{ pending, security int }{{-5, 3}, {2, 900}, {1 << 40, 1 << 41}, {0, 0}} {
		u := models.UpdateInfo{PackageManager: "apt", PendingUpdates: tc.pending, PendingSecurityCount: tc.security}
		limitUpdatesSection(&u)
		assert.GreaterOrEqual(t, u.PendingUpdates, 0)
		assert.LessOrEqual(t, u.PendingUpdates, models.MaxPendingUpdatesTotal)
		assert.LessOrEqual(t, u.PendingSecurityCount, u.PendingUpdates, "pending=%d security=%d", tc.pending, tc.security)
		assert.GreaterOrEqual(t, u.PendingSecurityCount, 0)
	}
}
