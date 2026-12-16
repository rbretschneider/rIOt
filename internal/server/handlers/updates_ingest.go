package handlers

import (
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Ingest limits of the updates section (PATCH-DASH-001 AD-011, rule 10).
// Everything an agent sends is untrusted. The section is cleaned right after
// decoding, before the size check, storage and broadcast, and it is never a
// reason to reject a report: what is too large or unknown is cut or dropped.

const (
	// maxUpdatesTextRunes bounds the short texts of the section that no list
	// limit covers (package manager, hold enforcement, kernel version, statuses).
	maxUpdatesTextRunes = 64
	// maxRebootReasons bounds updates.reboot_required_reasons.
	maxRebootReasons = 8
)

// limitUpdatesSection cleans and bounds the updates section of one report in
// place. A nil section is left alone. It applies, in this order:
//
//  1. security rows first, so a cut keeps them whatever order the agent sent;
//  2. models.LimitReported: at most 1,000 package rows with names, versions and
//     sources cleaned and cut to 128 characters, held lists, patch actions and
//     platform, and pending_updates raised to the rows kept;
//  3. counts that cannot be more than the total are held to it, and none is
//     negative;
//  4. the remaining agent-supplied texts are cleaned and cut.
func limitUpdatesSection(u *models.UpdateInfo) {
	if u == nil {
		return
	}
	u.Updates = securityFirst(u.Updates)
	u.LimitReported()

	u.TotalInstalled = clampCount(u.TotalInstalled, models.MaxPendingUpdatesTotal)
	u.PendingSecurityCount = clampCount(u.PendingSecurityCount, u.PendingUpdates)
	u.PendingRebootClassCount = clampCount(u.PendingRebootClassCount, u.PendingUpdates)

	for i := range u.Updates {
		if u.Updates[i].Class != "kernel" && u.Updates[i].Class != "gpu_driver" {
			u.Updates[i].Class = ""
		}
	}

	u.PackageManager = cleanShort(u.PackageManager)
	u.PendingKernelVersion = cleanShort(u.PendingKernelVersion)
	u.HoldEnforcement = cleanShort(u.HoldEnforcement)
	u.RebootRequiredReasons = cleanReasons(u.RebootRequiredReasons)
	if u.LastCheckTime != nil && u.LastCheckTime.IsZero() {
		u.LastCheckTime = nil
	}
	if u.OtherHolds != nil {
		u.OtherHolds.Status = cleanShort(u.OtherHolds.Status)
		u.OtherHolds.Total = clampCount(u.OtherHolds.Total, models.MaxPendingUpdatesTotal)
	}
	if u.ReleaseUpgrade != nil {
		u.ReleaseUpgrade.Status = cleanShort(u.ReleaseUpgrade.Status)
		u.ReleaseUpgrade.Name = models.CleanUpdateText(u.ReleaseUpgrade.Name)
	}
}

// securityFirst moves the rows flagged as security to the front, keeping the
// order inside both groups. The cut of LimitReported then drops the others.
func securityFirst(rows []models.PendingUpdate) []models.PendingUpdate {
	if len(rows) == 0 {
		return rows
	}
	out := make([]models.PendingUpdate, 0, len(rows))
	for _, security := range []bool{true, false} {
		for _, row := range rows {
			if isSecurityRow(row) == security {
				out = append(out, row)
			}
		}
	}
	return out
}

func isSecurityRow(row models.PendingUpdate) bool {
	return row.Security == models.SecurityYes || row.IsSecurity
}

// clampCount holds n between 0 and max.
func clampCount(n, max int) int {
	if n < 0 {
		return 0
	}
	if n > max {
		return max
	}
	return n
}

// cleanShort cleans a short text and cuts it to maxUpdatesTextRunes characters.
func cleanShort(s string) string {
	cleaned := models.CleanUpdateText(s)
	runes := []rune(cleaned)
	if len(runes) > maxUpdatesTextRunes {
		return string(runes[:maxUpdatesTextRunes])
	}
	return cleaned
}

// cleanReasons cleans each reason, drops the empty ones and keeps at most
// maxRebootReasons.
func cleanReasons(reasons []string) []string {
	var out []string
	for _, r := range reasons {
		if len(out) >= maxRebootReasons {
			break
		}
		if cleaned := cleanShort(r); cleaned != "" {
			out = append(out, cleaned)
		}
	}
	return out
}
