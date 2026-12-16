//go:build !linux

package maintenance

import "context"

// runPlanCommand is only implemented on Linux.
func runPlanCommand(context.Context, func(string, []string) bool, planCommandSpec) (PlanOutput, error) {
	return PlanOutput{}, ErrUnsupported
}

// readAutoMarks is only implemented on Linux.
func readAutoMarks(string) (*autoMarks, error) { return nil, ErrUnsupported }

// readOSRelease is only implemented on Linux.
func readOSRelease() (osRelease, error) { return osRelease{}, ErrUnsupported }
