//go:build linux

package main

// Covers AC-065 and the clock bound of AD-006: a block must really be entered,
// and must end within 2 x R / L hours (R retained records, L the limit).

import (
	"errors"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

func TestRunLimit_PD_AC065_ClockBlockIsEnteredAndEnds(t *testing.T) {
	for _, tc := range []struct {
		name  string
		n     int
		bound time.Duration
	}{
		{"12 records 1..12 minutes ahead of the clock", 12, 2 * time.Hour},
		{"28 records 1..28 minutes ahead of the clock", 28, 4*time.Hour + 40*time.Minute},
	} {
		t.Run("[AC-065] "+tc.name, func(t *testing.T) {
			g := newStartRig(t)
			g.runner.alternate = true
			begin := g.clock()
			g.seedRunsAt(begin.Add(time.Minute), tc.n, time.Minute)
			step := time.Minute
			lastAdmitted, longest := begin, time.Duration(0)
			admitted, refused, firstRefused := 0, 0, false
			end := begin.Add(7 * time.Hour)
			for at := begin; at.Before(end); at = at.Add(step) {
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
					if at.Equal(begin) {
						firstRefused = true
					}
					refused++
				default:
					t.Fatalf("attempt at +%v: %v", at.Sub(begin), err)
				}
			}
			if gap := end.Sub(lastAdmitted); gap > longest {
				longest = gap
			}
			t.Logf("admitted %d, refused %d, first attempt refused %v, longest gap %v (bound %v)", admitted, refused, firstRefused, longest, tc.bound)
			if !firstRefused || refused == 0 {
				t.Fatal("no block was entered: the bound is not tested")
			}
			if longest > tc.bound+step {
				t.Errorf("longest gap %v exceeds the ADD bound %v", longest, tc.bound)
			}
		})
	}
}
