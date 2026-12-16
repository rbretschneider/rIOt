package launcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// SEC-001: what an elevated launcher command creates passes the owner rule,
// whoever ran the script.
func TestOwnerSEC001_CreatedFilesBelongToAdministrators(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs administrator rights; runs on the GitHub runner")
	}
	require.NoError(t, ownByAdministrators())
	p := filepath.Join(t.TempDir(), "x")
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	require.NoError(t, err)
	o, _, err := sd.Owner()
	require.NoError(t, err)
	assert.Equal(t, "S-1-5-32-544", o.String())
}
