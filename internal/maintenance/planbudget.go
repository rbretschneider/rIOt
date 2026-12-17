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

// Limits of the installing modes (PATCH-DASH-001 AD-004 "Time budget", slice 9).
// Every limit is per command unless a step says otherwise. They are the numbers of
// the AD-004 table, and TestPlanBudget_PD_AC070_* adds them up against the 15, 30
// and 35 minutes of the design. A new apt command needs a row there.
const (
	limitState   = 15 * time.Second // steps 1, 4 and 12: the cheap reads, and the comparison
	limitPlan    = 2 * time.Minute  // step 5: F
	limitTargets = time.Minute      // step 6: apt-get indextargets
	limitList    = 30 * time.Second // step 7: one list read
	limitNoPins  = 90 * time.Second // step 8: the plan without pins
	limitProof   = 2 * time.Minute  // step 9: P
	limitCheck   = 90 * time.Second // step 13: apt-get check
	limitMarks   = 75 * time.Second // step 14: apt-mark auto and the reads around it
	limitRefresh = 5 * time.Minute  // step 2: the strict refresh
	limitLocks   = 2 * time.Minute  // step 3: waiting for the three locks
	limitSave    = 15 * time.Second // step 15: saving the result

	// installReserve is what must remain of the run when the install starts.
	installReserve = 15 * time.Minute
)

const (
	// PlanRunBudget is the time of one installing run: the install ends by itself
	// at this point, and a download keeps installReserve free before it.
	PlanRunBudget = WorkerBudget
	// PlanStartAllowance is what the start of the helper (the prerequisites) may use.
	PlanStartAllowance = 10 * time.Second
	// PlanTwoKilledAllowance is the time of two commands that are killed after the
	// install ends by itself (the grace of a quiet command, twice).
	PlanTwoKilledAllowance = 3 * PlanQuietGrace
	// PlanStopApt is what stopping a running apt takes: the grace of the install
	// and the 5 s drain of the runner.
	PlanStopApt = TerminationGrace + 5*time.Second
	// PlanPostRefreshMinimum is what must remain of the run for the one strict
	// refresh after the locks are released (AD-004: 7 of 30 minutes).
	PlanPostRefreshMinimum = 7 * time.Minute
)

// The numbers behind the package limit (ADD 0.5, C27). The formula is the smaller
// of MaxPlanTokens and reserve x measured packages / (2 x measured seconds), with
// the work per package counted twice because it is one host and one mix.
// maxPlanPackages is the cap of the formula: the most tokens a plan may name. A test
// pins it to MaxPlanTokens, which lives in the plan library.
const maxPlanPackages = 500

const (
	// PlanMeasuredPackages and PlanMeasuredSeconds are M16: 35 packages took about
	// 95 s of dpkg work on the slowest host.
	PlanMeasuredPackages = 35
	PlanMeasuredSeconds  = 95
	// PlanPackageLimit is the most packages one Security only run installs.
	PlanPackageLimit = 110
)

// PackageLimitFormula is the package limit of ADD 0.5 for a reserve in seconds and
// a measured run of packages in seconds, rounded down and capped at MaxPlanTokens.
func PackageLimitFormula(reserveSeconds, packages, seconds int) int {
	if reserveSeconds <= 0 || packages <= 0 || seconds <= 0 {
		return 0
	}
	n := reserveSeconds * packages / (2 * seconds)
	return min(n, maxPlanPackages)
}

// PlanActionKind names the two installing actions for the budget sums.
type PlanActionKind int

const (
	// PlanKindSecurityOnly is Security only.
	PlanKindSecurityOnly PlanActionKind = iota + 1
	// PlanKindSelected is Patch selected (slice 10).
	PlanKindSelected
)

// PlanLimitBeforeDownload is the sum of the limits from the start to the saved
// plan: the first state read, the refresh, the lock wait, the state under the
// locks, F, for Security only the targets and one list read, the plan without
// pins if withPins, and P. It is 13:00 without pins and 14:30 with them (11:30 and 13:00 for Patch
// selected, which reads no list).
func PlanLimitBeforeDownload(kind PlanActionKind, withPins bool) time.Duration {
	sum := limitState + limitRefresh + limitLocks + limitState + limitPlan + limitProof
	if kind == PlanKindSecurityOnly {
		sum += limitTargets + limitList
	}
	if withPins {
		sum += limitNoPins
	}
	return sum
}

// PlanLimitAfterInstall is the sum of steps 12 to 15, which have a budget of their
// own: the comparison, apt's check, the marks and the saved result. It is 3:15.
func PlanLimitAfterInstall() time.Duration {
	return limitState + limitCheck + limitMarks + limitSave
}

// PlanRunEndsByItself is the latest end of a run whose install ends at the run
// budget by itself: the budget, the steps after it, two killed commands and the
// prerequisites. It is 33:55.
func PlanRunEndsByItself() time.Duration {
	return PlanRunBudget + PlanLimitAfterInstall() + PlanTwoKilledAllowance + PlanStartAllowance
}

// PlanRunEndsStopped is the latest end of a run whose install is stopped at the
// run budget: the time to stop apt, the comparison is skipped with the check (the
// result is interrupted already), then the marks, the saved result and the
// prerequisites. It is 33:45.
func PlanRunEndsStopped() time.Duration {
	return PlanRunBudget + PlanStopApt + limitState + limitMarks + limitSave + limitSave + PlanStartAllowance
}

// PlanAptCommands counts the apt commands of one run (ADD AD-004 "Which apt
// commands run"): Security only 7 to 9, Patch selected 6 to 8. withPins adds the
// plan without pins, marks adds apt-mark auto.
func PlanAptCommands(kind PlanActionKind, withPins, marks bool) int {
	n := 6 // update, F, P, download, install, check
	if kind == PlanKindSecurityOnly {
		n++ // indextargets
	}
	if withPins {
		n++
	}
	if marks {
		n++
	}
	return n
}
