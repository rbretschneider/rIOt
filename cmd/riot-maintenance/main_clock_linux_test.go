//go:build linux

package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// PATCH-DASH-001 S1-03: a time less than 60 minutes ahead of the clock is recent
// too, so a clock that goes back by less than an hour cannot open the run limit,
// and a clock fault never stops patching for good.

func TestRunLimit_PD_AC065_ClockBackKeepsTheLimit(t *testing.T) {
	g := newStartRig(t)
	first := g.seedRuns(12)
	// The clock goes back 50 minutes from the moment after the twelfth run.
	g.now = first.Add(12*time.Minute - 50*time.Minute)
	t.Run("[AC-065] 12 runs, clock 50 minutes back: refused, and no command runs", func(t *testing.T) {
		calls := len(g.runner.calls)
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("start = %v; want the run limit: the runs before the jump still count", err)
		}
		if len(g.runner.calls) != calls {
			t.Error("a refused start ran a command")
		}
	})
	t.Run("[AC-065] 59:59 after the oldest start it is still refused", func(t *testing.T) {
		g.now = first.Add(60*time.Minute - time.Second)
		if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
			t.Fatalf("start = %v; want the run limit", err)
		}
	})
	t.Run("[AC-065] when the clock passes the oldest start by 60:00 it is admitted", func(t *testing.T) {
		g.now = first.Add(60 * time.Minute)
		if err := g.start(); err != nil {
			t.Fatalf("start = %v; the oldest run is no longer recent", err)
		}
	})
}

func TestRunLimit_PD_AC065_FarClockNeverStopsPatching(t *testing.T) {
	const year = 365 * 24 * time.Hour
	t.Run("[AC-065] a clock 56 years back: the next run is admitted with no operator step", func(t *testing.T) {
		g := newStartRig(t)
		g.seedRuns(12)
		g.now = g.now.Add(-56 * year)
		if err := g.start(); err != nil {
			t.Fatalf("start = %v; records 56 years ahead must not block patching", err)
		}
		if err := g.start(); err != nil {
			t.Fatalf("the second start = %v", err)
		}
	})
	t.Run("[AC-065] records 10 years ahead of the clock: the next run is admitted", func(t *testing.T) {
		g := newStartRig(t)
		g.seedRunsAt(g.clock().Add(10*year), 28, time.Minute)
		if err := g.start(); err != nil {
			t.Fatalf("start = %v; records 10 years ahead must not block patching", err)
		}
	})
	for _, step := range []time.Duration{10 * time.Minute} {
		t.Run(fmt.Sprintf("[AC-065] 28 dense records, clock 5 hours back, an attempt every %v: no long gap between admitted runs", step), func(t *testing.T) {
			g := newStartRig(t)
			g.runner.alternate = true
			g.seedRunsAt(g.clock().Add(-27*time.Minute), 28, time.Minute)
			jump := g.clock().Add(-5 * time.Hour)
			lastAdmitted, longest := jump, time.Duration(0)
			admitted, refused := 0, 0
			end := jump.Add(7 * time.Hour)
			for at := jump; at.Before(end); at = at.Add(step) {
				g.now = at
				err := g.start()
				switch {
				case err == nil:
					if gap := at.Sub(lastAdmitted); gap > longest {
						longest = gap
					}
					lastAdmitted = at
					admitted++
				case errors.Is(err, maintenance.ErrRunLimit) || errors.Is(err, maintenance.ErrHistoryFull):
					refused++
				default:
					t.Fatalf("attempt %v after the jump: %v", at.Sub(jump), err)
				}
			}
			if gap := end.Sub(lastAdmitted); gap > longest {
				longest = gap
			}
			t.Logf("%d attempts admitted, %d refused, longest gap between admitted runs %v", admitted, refused, longest)
			if admitted == 0 {
				t.Fatal("no run was admitted in 7 hours")
			}
			if limit := 4*time.Hour + 40*time.Minute + step; longest > limit {
				t.Errorf("the longest gap between admitted runs was %v, more than %v", longest, limit)
			}
		})
	}
}
