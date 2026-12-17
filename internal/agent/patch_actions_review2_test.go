package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6, second round).

// Covers AC-065 (the words of R18): the wait is rounded UP to whole minutes ("1:30 left" reads "2 minutes").
func TestCheckNow_PD_AC065_TheWaitIsRoundedUpToWholeMinutes(t *testing.T) {
	now := newCheckRig(t).clk.Now()
	for _, tc := range []struct {
		oldest time.Duration
		text   string
	}{
		{time.Hour - 90*time.Second, "Try again in 2 minutes."},
		{time.Hour - 61*time.Second, "Try again in 2 minutes."},
		{time.Hour - 60*time.Second, "Try again in 1 minute."},
		{time.Hour - 10*time.Minute, "Try again in 10 minutes."},
	} {
		g := newCheckRig(t)
		g.starts = append(g.starts, now.Add(-tc.oldest))
		for i := 0; i < 11; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(i+1)*time.Second))
		}
		r := g.run(context.Background(), nil)
		assert.Equal(t, models.RefusedRunLimit, r.Step)
		assert.Contains(t, r.Message, tc.text, "oldest start %v ago", tc.oldest)
	}
}

// Covers AC-026 (order of the refusals): with patching off and the run limit reached together, the
// owner reads R1 first (the setting is the thing to fix), as in the design order R1, R4, R3, R18.
func TestCheckNow_PD_AC026_PatchingOffIsRefusedBeforeTheRunLimit(t *testing.T) {
	g := newCheckRig(t)
	g.a.config.Commands.AllowPatching = false
	now := g.clk.Now()
	for i := 0; i < 12; i++ {
		g.starts = append(g.starts, now.Add(-time.Duration(i+1)*time.Minute))
	}
	assert.Equal(t, models.RefusedPatchingOff, g.run(context.Background(), nil).Step)
}

// Covers AC-026, ADD S6-02 "a command may always ask": a report whose question got no answer starts the
// 60 s pause, but a Check now inside that pause still asks, and runs when the helper answers.
func TestCheckNow_PD_AC026_ACommandAsksAgainInsideTheReportPause(t *testing.T) {
	g := newCheckRig(t)
	asks := 0
	g.m.capabilities = func(context.Context) ([]byte, error) {
		asks++
		if asks == 1 {
			return nil, context.DeadlineExceeded
		}
		return capsText("1,2,3"), nil
	}
	_, _, answered := g.a.helperCapabilities(context.Background(), false)
	assert.False(t, answered, "setup: the report got no answer")
	g.clk.Advance(5 * time.Second)
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-026] the command asks again inside the pause; got step %q: %s", r.Step, r.Message)
	assert.Equal(t, 2, asks)
}
