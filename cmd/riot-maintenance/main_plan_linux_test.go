//go:build linux

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

func planRequest() maintenance.PlanRequest {
	return maintenance.PlanRequest{Version: 3, CommandID: "3db2d182-61f4-4a4a-b515-243000000001", Mode: "check"}
}

func (g *startRig) asPlan(onRun func(maintenance.PlanRequest)) {
	g.seams.readInbox = func() (maintenance.Inbox, error) {
		g.log("readInbox")
		p := planRequest()
		return maintenance.Inbox{Plan: &p}, nil
	}
	g.seams.runPlan = func(_ context.Context, r maintenance.PlanRequest) error {
		g.log("runPlan")
		if onRun != nil {
			onRun(r)
		}
		return nil
	}
}

func TestCapabilities_PD_AC038_AnnouncesVersionFourAndTheSameTwoLines(t *testing.T) {
	got := capabilitiesText()
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 || lines[0] != "request-versions=1,2,3,4" || !strings.HasPrefix(lines[1], "extra-updaters=") || !strings.HasSuffix(got, "\n") {
		t.Errorf("[AC-038] --capabilities must stay two lines with versions 1,2,3,4, got %q", got)
	}
}

func TestStart_PD_AC038_PlanRequestRunsOnlyThePlanWorker(t *testing.T) {
	g := newStartRig(t)
	ran := 0
	g.asPlan(func(r maintenance.PlanRequest) {
		ran++
		if r.Mode != "check" {
			t.Errorf("[AC-038] the plan worker got mode %q", r.Mode)
		}
	})
	if err := g.start(); err != nil {
		t.Fatalf("[AC-038] %v", err)
	}
	if ran != 1 || len(g.runner.calls) != 0 {
		t.Errorf("[AC-038] the plan worker runs once (%d) and the existing worker runs nothing: %v", ran, g.runner.calls)
	}
	if got, want := strings.Join(g.events, ","), "readLimit,prerequisites,readInbox,runPlan"; got != want {
		t.Errorf("[AC-038] order = %s; want %s", got, want)
	}
	if entries := dirEntries(t, g.dir); entries != 0 {
		t.Errorf("[AC-053] the existing directory must stay untouched by a check, %d entries", entries)
	}
}

func TestStart_PD_AC065_RunsInTheNewDirectoryCountTowardsTheLimit(t *testing.T) {
	g := newStartRig(t)
	g.seedRuns(7)
	var other []time.Time
	for i := 0; i < 5; i++ {
		other = append(other, g.clock().Add(-time.Duration(i)*time.Minute))
	}
	g.seams.planStarts = func() []time.Time { g.log("planStarts"); return other }
	g.events = nil
	if err := g.start(); !errors.Is(err, maintenance.ErrRunLimit) {
		t.Fatalf("[AC-065] 7 + 5 recent runs reach the limit of 12, got %v", err)
	}
	if got := strings.Join(g.events, ","); strings.Contains(got, "prerequisites") || strings.Contains(got, "readInbox") {
		t.Errorf("[AC-065] a reached limit stops before the prerequisites: %s", got)
	}
}

func TestStart_PD_AC078_AFaultInTheNewDirectoryNeverStopsAFullRun(t *testing.T) {
	g := newStartRig(t)
	// The seam of production never fails; a nil seam stands for a missing directory.
	g.seams.planStarts = nil
	if err := g.start(); err != nil {
		t.Fatalf("[AC-078] a full run with nothing to count must run: %v", err)
	}
	if len(g.runner.calls) == 0 {
		t.Error("[AC-078] the full run did not start")
	}
	// And a plan run that cannot open its directory fails, without a package command.
	h := newStartRig(t)
	h.asPlan(nil)
	h.seams.runPlan = func(context.Context, maintenance.PlanRequest) error { return errors.New("directory missing") }
	if err := h.start(); err == nil {
		t.Error("[AC-078] a new action must refuse when its directory is unusable")
	}
	if len(h.runner.calls) != 0 {
		t.Errorf("[AC-078] a refused plan request runs nothing: %v", h.runner.calls)
	}
}

func TestStart_PD_AC038_APlanRequestWithoutAPlanWorkerRefuses(t *testing.T) {
	g := newStartRig(t)
	g.asPlan(nil)
	g.seams.runPlan = nil
	if err := g.start(); err == nil || len(g.runner.calls) != 0 {
		t.Errorf("[AC-038] want a refusal and no package command, got %v, %v", err, g.runner.calls)
	}
}

// Security only (version 4) goes through the same start order as Check now: the
// run limit and the prerequisites come first, then the request, then the worker of
// the mode. The run counts towards the limit like any other (PATCH-DASH-001 slice 9).
func TestStart_PD_AC043_ASecurityOnlyRequestReachesThePlanSeamAfterTheUsualChecks(t *testing.T) {
	g := newStartRig(t)
	var got maintenance.PlanRequest
	g.seams.readInbox = func() (maintenance.Inbox, error) {
		g.log("readInbox")
		p := maintenance.PlanRequest{Version: 4, CommandID: "3db2d182-61f4-4a4a-b515-243000000004", Mode: "security_only"}
		return maintenance.Inbox{Plan: &p}, nil
	}
	g.seams.runPlan = func(_ context.Context, r maintenance.PlanRequest) error {
		g.log("runPlan")
		got = r
		return nil
	}
	if err := g.start(); err != nil {
		t.Fatalf("[AC-043] %v", err)
	}
	if got.Mode != "security_only" || got.Version != 4 {
		t.Errorf("[AC-043] the plan seam got %+v", got)
	}
	if want := "readLimit,prerequisites,readInbox,runPlan"; strings.Join(g.events, ",") != want {
		t.Errorf("[AC-043] order = %s; want %s", strings.Join(g.events, ","), want)
	}
	if len(g.runner.calls) != 0 {
		t.Errorf("[AC-043] the existing worker must run nothing: %v", g.runner.calls)
	}
}
