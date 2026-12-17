package trustpath

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

// lsOutput is replaced by tests of this package only.
var lsOutput = runLs

func runLs(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ls", "-lde", path)
	cmd.Env = []string{"LC_ALL=C", "LANG=C"}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ls failed: %w", err)
	}
	if errb.Len() != 0 {
		return "", fmt.Errorf("ls wrote to stderr: %q", errb.String())
	}
	return out.String(), nil
}

// checkACL reads the access list. The flag character of the first line is not
// trusted (SEC-007): the lines after it are always read.
func checkACL(path string) error {
	out, err := lsOutput(path)
	if err != nil {
		return err
	}
	return ParseACL(out)
}
