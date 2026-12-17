//go:build linux

package maintenance

import (
	"context"
	"errors"
	"os"
)

// PlanExecRunner runs the one command of Check now with the fixed environment of
// the helper. The context carries the time limit; the grace is PlanQuietGrace and
// the captured output is bounded to CheckCaptureBytes. It never inherits the
// agent's environment or terminal.
type PlanExecRunner struct{}

// RunQuiet refuses anything but the strict refresh.
func (PlanExecRunner) RunQuiet(ctx context.Context, path string, args []string) (CommandResult, error) {
	if !CheckCommandAllowed(path, args) {
		return CommandResult{ExitCode: 1}, errors.New("command is outside the fixed check plan")
	}
	return runProcessBounded(ctx, path, args, PlanQuietGrace, os.Stdout, os.Stderr, CheckCaptureBytes)
}
