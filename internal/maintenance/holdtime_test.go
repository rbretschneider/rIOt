package maintenance

import (
	"testing"
	"time"
)

func TestHoldTime_PD_AC079_WorkTimeFitsSlowestHost(t *testing.T) {
	t.Run("[AC-079] 2:00 remaining gives 1:45 of work, a 10 s grace and a 5 s drain", func(t *testing.T) {
		work, grace, drain := SplitHoldTime(CleanupBudget)
		if work != 105*time.Second || grace != 10*time.Second || drain != 5*time.Second {
			t.Errorf("split of %s = work %s, grace %s, drain %s; want 1m45s, 10s, 5s", CleanupBudget, work, grace, drain)
		}
	})
	t.Run("[AC-079] the work time is more than four times the slowest measured apt-mark showhold", func(t *testing.T) {
		const slowestShowHold = 23 * time.Second
		work, _, _ := SplitHoldTime(CleanupBudget)
		if work < 4*slowestShowHold {
			t.Errorf("work time %s is under four times %s", work, slowestShowHold)
		}
	})
	t.Run("[AC-079] the parts never exceed the remaining time, down to one second", func(t *testing.T) {
		for remaining := time.Second; remaining <= CleanupBudget; remaining += 250 * time.Millisecond {
			work, grace, drain := SplitHoldTime(remaining)
			if work < 0 || grace < 0 || drain < 0 {
				t.Fatalf("remaining %s gave a negative part: %s %s %s", remaining, work, grace, drain)
			}
			if work+grace+drain > remaining {
				t.Fatalf("remaining %s: work %s + grace %s + drain %s exceeds it", remaining, work, grace, drain)
			}
		}
	})
	t.Run("[AC-079] under 20 s half of the time is grace, under 10 s a tenth is drain", func(t *testing.T) {
		work, grace, drain := SplitHoldTime(16 * time.Second)
		if grace != 8*time.Second || drain != 5*time.Second || work != 3*time.Second {
			t.Errorf("16 s: work %s, grace %s, drain %s; want 3s, 8s, 5s", work, grace, drain)
		}
		work, grace, drain = SplitHoldTime(5 * time.Second)
		if grace != 2500*time.Millisecond || drain != 500*time.Millisecond || work != 2*time.Second {
			t.Errorf("5 s: work %s, grace %s, drain %s; want 2s, 2.5s, 500ms", work, grace, drain)
		}
	})
	t.Run("[AC-079] no time remaining gives no time at all", func(t *testing.T) {
		for _, remaining := range []time.Duration{0, -time.Second} {
			if work, grace, drain := SplitHoldTime(remaining); work != 0 || grace != 0 || drain != 0 {
				t.Errorf("remaining %s gave %s %s %s", remaining, work, grace, drain)
			}
		}
	})
	t.Run("[AC-079] the hold grace is 10 s and the package-run bounds keep their values", func(t *testing.T) {
		if HoldTerminationGrace != 10*time.Second {
			t.Errorf("HoldTerminationGrace = %s, want 10s", HoldTerminationGrace)
		}
		if WorkerBudget != 30*time.Minute || CleanupBudget != 2*time.Minute || TerminationGrace != 90*time.Second {
			t.Errorf("package-run bounds changed: %s %s %s", WorkerBudget, CleanupBudget, TerminationGrace)
		}
	})
}
