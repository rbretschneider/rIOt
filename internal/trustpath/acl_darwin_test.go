package trustpath

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// SEC-007: the output of ls decides, an error or output on stderr is unsafe.
func TestTrustPathSEC007_LsFailureIsUnsafe(t *testing.T) {
	saved := lsOutput
	defer func() { lsOutput = saved }()
	lsOutput = func(string) (string, error) { return "", errors.New("boom") }
	assert.Error(t, checkACL("/x"), "a failing ls means unsafe")
	lsOutput = func(string) (string, error) {
		return "drwxr-xr-x@ 3 root wheel 96 Jan 1 00:00 /x\n 0: user:a allow write\n", nil
	}
	assert.Error(t, checkACL("/x"), "an '@' folder with an access list is not skipped")
}
