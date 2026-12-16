package maintenance

import (
	"context"
	"testing"
	"time"
)

// PATCH-DASH-001 S1-06: every updated_at and finished_at that the worker or the
// recovery writes into a record is the later of the clock and the record's own
// started_at. Record.Validate does not change, so older helpers and agents still
// read every record.

func TestRecover_PD_AC079_RecordAheadOfTheClockIsClosed(t *testing.T) {
	for _, version := range []int{1, 2} {
		for _, ahead := range []struct {
			name string
			by   time.Duration
		}{
			{"1 s", time.Second},
			{"50 minutes", 50 * time.Minute},
			{"10 years", 10 * 365 * 24 * time.Hour},
		} {
			t.Run("[AC-079] a version "+string(rune('0'+version))+" run that began "+ahead.name+" ahead of the clock is closed as interrupted", func(t *testing.T) {
				g := newExtraRig(t)
				started := g.clock.Now().Add(ahead.by)
				rec := Record{
					Version: version, CommandID: testRequest().CommandID, Mode: "full",
					StartedAt: started, UpdatedAt: started, Outcome: "running", Phase: "upgrade",
					HoldsReleased: true, Holds: HoldSnapshot{Packages: []string{"linux-image-generic"}, Versions: map[string]string{"linux-image-generic": "1"}},
				}
				if version == 2 {
					rec.RequestedExtraUpdaters = []string{"dietpi"}
				}
				if err := rec.Validate(); err != nil {
					t.Fatalf("the open record itself must be valid: %v", err)
				}
				got, err := g.w.RecoverInterrupted(context.Background(), rec)
				if err != nil {
					t.Fatalf("recovery failed, so every later start would fail too: %v", err)
				}
				if got.Outcome != "interrupted" || got.HoldsReleased {
					t.Errorf("outcome %q, holds released %v: want interrupted with the holds put back", got.Outcome, got.HoldsReleased)
				}
				if len(g.log) != 1 || g.log[0] != "holds:restore" {
					t.Errorf("events %v, want one hold restore", g.log)
				}
				if !got.UpdatedAt.Equal(started) || got.FinishedAt == nil || !got.FinishedAt.Equal(started) {
					t.Errorf("updated_at %v and finished_at %v must both equal started_at %v", got.UpdatedAt, got.FinishedAt, started)
				}
				if err := got.Validate(); err != nil {
					t.Errorf("the closed record is invalid: %v", err)
				}
				if saved, err := g.store.Current(); err != nil || !saved.Terminal() {
					t.Errorf("the store did not take the closed record: %+v %v", saved, err)
				}
			})
		}
	}
	t.Run("[AC-079] with a clock that runs forward the closing time is the clock, as before", func(t *testing.T) {
		g := newExtraRig(t)
		started := g.clock.Now().Add(-time.Hour)
		rec := Record{Version: 1, CommandID: testRequest().CommandID, Mode: "full", StartedAt: started, UpdatedAt: started, Outcome: "running", Phase: "upgrade"}
		got, err := g.w.RecoverInterrupted(context.Background(), rec)
		if err != nil || !got.UpdatedAt.Equal(g.clock.Now()) || !got.FinishedAt.Equal(g.clock.Now()) {
			t.Errorf("updated_at %v finished_at %v err %v; want the clock %v", got.UpdatedAt, got.FinishedAt, err, g.clock.Now())
		}
	})
}

func TestExecute_PD_AC079_ClockStepsBackDuringARun(t *testing.T) {
	for _, tc := range []struct {
		name    string
		req     Request
		stepsAt string
	}{
		{"version 1", testRequest(), "/usr/bin/dpkg --audit"},
		{"version 2 with DietPi", v2Request("full"), "/usr/bin/dpkg --audit"},
	} {
		t.Run("[AC-079] "+tc.name+": the clock goes 2 hours back after the second step, and the run ends as it would have", func(t *testing.T) {
			g := newExtraRig(t)
			started := g.clock.Now()
			g.runner.after[tc.stepsAt] = func() { g.clock.Advance(-2 * time.Hour) }
			rec, err := g.run(tc.req)
			if err != nil {
				t.Fatalf("Execute = %v", err)
			}
			if rec.Outcome != "success" {
				t.Errorf("outcome %q (%s); the clock step must not change what the run did", rec.Outcome, rec.Summary)
			}
			if !rec.StartedAt.Equal(started) {
				t.Fatalf("started_at moved: %v", rec.StartedAt)
			}
			if !rec.UpdatedAt.Equal(started) || rec.FinishedAt == nil || !rec.FinishedAt.Equal(started) {
				t.Errorf("updated_at %v and finished_at %v must equal started_at %v", rec.UpdatedAt, rec.FinishedAt, started)
			}
			for i, saved := range g.store.records {
				if err := saved.Validate(); err != nil {
					t.Errorf("saved record %d (%s) cannot be read back: %v", i, saved.Phase, err)
				}
				if saved.UpdatedAt.Before(saved.StartedAt) {
					t.Errorf("saved record %d (%s) ends before it began", i, saved.Phase)
				}
			}
			if last, err := g.store.Current(); err != nil || !last.Terminal() {
				t.Errorf("the run left no terminal record: %+v %v", last, err)
			}
		})
	}
}
