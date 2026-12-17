package maintenance

import "time"

// Limits of the new actions that slice 6 (Check now) uses (PATCH-DASH-001 AD-004
// "Time budget", AD-007, AD-006). Every number lives here so that one test can add
// them up. Slice 9 adds the limits of the installing modes and the package limit
// of 110 to this file.
const (
	// CheckInterval is the shortest gap between two Check now runs that were not
	// refused (FR-046, DR-13). Root and server each enforce it.
	CheckInterval = 10 * time.Minute

	// CheckPrerequisiteAllowance is what the helper's own start (the checks of
	// CheckPrerequisites) may use before the run's own budget starts.
	CheckPrerequisiteAllowance = 10 * time.Second
	// CheckRefreshLimit bounds the one apt-get update. The slowest measured host
	// finishes a whole Patch everything run, refresh included, in under 171 s (M15).
	CheckRefreshLimit = 5 * time.Minute
	// PlanQuietGrace is the SIGTERM to SIGKILL grace of a command that changes no
	// package. Only a real install keeps the long grace.
	PlanQuietGrace = 10 * time.Second
	// CheckStopAllowance is the grace plus the 5 s drain of the runner.
	CheckStopAllowance = PlanQuietGrace + 5*time.Second
	// CheckFinishAllowance is what writing the record and restoring the list times
	// may use after the refresh has ended.
	CheckFinishAllowance = 15 * time.Second
	// CheckBudget is the budget of the whole worker. The run is 5:40 at the
	// longest, the agent allows 9 minutes and the unit 35.
	CheckBudget = 6 * time.Minute

	// CheckAgentLimit and PlanUnitLimit are the outer limits the sum is tested
	// against: the agent's default-class limit and the unit's RuntimeMaxSec.
	CheckAgentLimit = 9 * time.Minute
	PlanUnitLimit   = 35 * time.Minute

	// PlanQuietOutputBytes bounds the output of a record of a run that provably
	// did nothing (class N), and PlanOutputBytes the output of any other.
	PlanQuietOutputBytes = 24 << 10
	PlanOutputBytes      = 64 << 10
	// CheckCaptureBytes is how much of the refresh output is read to look for a
	// failure marker. A cut output counts as a failed refresh, so a host with many
	// repositories is not made to fail by the 24 KiB of the record.
	CheckCaptureBytes = MaxOutputBytes
)

// CheckRunTime is the longest a Check now run takes after the helper has started:
// the prerequisites, the refresh, the time to stop it and the time to finish.
func CheckRunTime() time.Duration {
	return CheckPrerequisiteAllowance + CheckRefreshLimit + CheckStopAllowance + CheckFinishAllowance
}
