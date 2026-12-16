package maintenance

import "time"

// holdDrain is the time left to drain the output pipes after the process has
// ended.
const holdDrain = 5 * time.Second

// SplitHoldTime divides the time that remains for one hold command into the
// work time, the SIGTERM to SIGKILL grace and the output drain. The three parts
// always add up to at most remaining, so a hold command ends inside the
// independent cleanup budget (PATCH-DASH-001 AD-006).
//
// The usual split is a grace of HoldTerminationGrace and a drain of 5 s. When
// little time remains: with less than 20 s, half of it is grace, and
// with less than 10 s a tenth of it is drain. A remaining time of zero or less
// gives no time at all.
func SplitHoldTime(remaining time.Duration) (work, grace, drain time.Duration) {
	if remaining <= 0 {
		return 0, 0, 0
	}
	grace = HoldTerminationGrace
	if remaining < grace+10*time.Second {
		grace = remaining / 2
	}
	drain = holdDrain
	if remaining < 10*time.Second {
		drain = remaining / 10
	}
	return remaining - grace - drain, grace, drain
}
