//go:build !linux

package maintenance

import "time"

// PlanRunStarts has nothing to count: detached maintenance exists only on Linux.
func PlanRunStarts() []time.Time { return nil }

// ReadPlanRunning reports no unfinished new run off Linux.
func ReadPlanRunning() (PlanRunning, error) { return PlanRunning{}, nil }

// ReadPlanTerminal has no record off Linux.
func ReadPlanTerminal(string) (PlanRecord, error) { return PlanRecord{}, ErrUnsupported }

// RunStartsForAgent cannot count off Linux.
func RunStartsForAgent() ([]time.Time, error) { return nil, ErrUnsupported }

// ReadAnyInbox is unsupported off Linux.
func ReadAnyInbox() (Inbox, error) { return Inbox{}, ErrUnsupported }

// WritePlanRequest is unsupported off Linux.
func WritePlanRequest(PlanRequest) error { return ErrUnsupported }
