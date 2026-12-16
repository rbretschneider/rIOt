package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReportPlanRecords_PD_AC053_SaysWhatTheInstallerDidOrDidNotDo(t *testing.T) {
	dir := t.TempDir()
	assert.Contains(t, captureStdout(func() { reportPlanRecords(dir) }), "exists")
	missing := filepath.Join(dir, "missing")
	out := captureStdout(func() { reportPlanRecords(missing) })
	assert.Contains(t, out, "does not exist")
	assert.Contains(t, out, "Patch everything and Repair are not affected", "[AC-053] a missing directory never touches the existing modes")
	file := filepath.Join(dir, "file")
	assert.NoError(t, os.WriteFile(file, []byte("x"), 0o600))
	assert.Contains(t, captureStdout(func() { reportPlanRecords(file) }), "is not a directory")
	assert.NoDirExists(t, missing, "[AC-053] doctor never creates it")
}
