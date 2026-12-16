//go:build !linux

package maintenance

import "context"

// PlanExecRunner does not run anything off Linux.
type PlanExecRunner struct{}

// RunQuiet is unsupported off Linux.
func (PlanExecRunner) RunQuiet(context.Context, string, []string) (CommandResult, error) {
	return CommandResult{}, ErrUnsupported
}
