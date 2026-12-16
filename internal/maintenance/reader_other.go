//go:build !linux

package maintenance

import "context"

// RunPlanCommand is only implemented on Linux.
func RunPlanCommand(context.Context, func(string, []string) bool, PlanCommandSpec) (PlanOutput, error) {
	return PlanOutput{}, ErrUnsupported
}

// ReadAutoMarks is only implemented on Linux.
func ReadAutoMarks(string) (*AutoMarks, error) { return nil, ErrUnsupported }

// ReadOSRelease is only implemented on Linux.
func ReadOSRelease() (OSRelease, error) { return OSRelease{}, ErrUnsupported }
