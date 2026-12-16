package trustpath

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// systemFolder is a folder only the system may change on every platform here.
func systemFolder(t *testing.T) string {
	t.Helper()
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			t.Skip("no system root")
		}
		return filepath.Join(root, "System32")
	default:
		if _, err := os.Stat("/usr/bin"); err != nil {
			t.Skip("no /usr/bin")
		}
		return "/usr/bin"
	}
}

func TestTrustPathAC005_UserFolderIsRefusedAndNamed(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		require.NoError(t, os.Chmod(dir, 0o777))
	}
	err := Check([]string{dir}, Options{})
	var v *Violation
	require.ErrorAs(t, err, &v, "a folder an ordinary user can write must be refused")
	assert.Equal(t, filepath.Clean(dir), v.Path, "the violation names the offending folder")
	assert.NotEmpty(t, v.Reason)
	assert.Contains(t, Describe(err), dir)
}

func TestTrustPathAC005_SystemFolderPasses(t *testing.T) {
	assert.NoError(t, Check([]string{systemFolder(t)}, Options{}), "a system folder passes the strict rule and its ancestors the ancestor rule")
}

func TestTrustPathSEC001_BeforeInstallAllowsMissingButNotExistingUnsafe(t *testing.T) {
	missing := filepath.Join(systemFolder(t), "riot-trustpath-test-missing")
	assert.Error(t, Check([]string{missing}, Options{}), "a missing item is unsafe after the install")
	assert.NoError(t, Check([]string{missing}, Options{BeforeInstall: true}), "a missing item is fine before the install")

	planted := t.TempDir()
	assert.Error(t, Check([]string{planted}, Options{BeforeInstall: true}), "an existing item must pass even before the install")
}

func TestTrustPathSEC001_MissingItemUnderUnsafeParentIsRefused(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "riot")
	err := Check([]string{missing}, Options{BeforeInstall: true})
	assert.Error(t, err, "an unsafe ancestor is refused although the item is missing")
}

func TestTrustPathAC005_LinkIsRefusedForOwnItems(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "l")
	if err := os.Symlink(systemFolder(t), link); err != nil {
		t.Skip("no symlinks: ", err)
	}
	var v *Violation
	require.ErrorAs(t, Check([]string{link}, Options{}), &v)
	assert.NotEmpty(t, v.Path)
}

func TestTrustPathSEC007_ACLParser(t *testing.T) {
	head := "drwxr-xr-x@ 3 root  wheel  96 Jan  1 00:00 /opt/riot\n"
	cases := []struct {
		name, out string
		bad       bool
	}{
		{"no list", head, false},
		{"at sign with allow write entry", head + " 0: user:alice allow write,delete\n", true},
		{"plus sign with allow add_file", "drwxr-xr-x+ 3 root wheel 96 Jan 1 00:00 /x\n 0: group:staff allow add_file\n", true},
		{"read only allow", head + " 0: group:everyone allow list,search,readattr\n", false},
		{"deny write is ignored", head + " 0: group:everyone deny write\n", false},
		{"unknown right in allow", head + " 0: user:bob allow frobnicate\n", true},
		{"unknown line", head + "something unexpected\n", true},
		{"inherited write", head + " 1: user:bob inherited allow delete_child,file_inherit\n", true},
		{"windows line endings", head + " 0: user:alice allow append\r\n", true},
		{"user name with space", head + " 0: user:Some Person allow chown\n", true},
	}
	for _, c := range cases {
		err := ParseACL(c.out)
		if c.bad {
			assert.Error(t, err, "%s must be unsafe", c.name)
		} else {
			assert.NoError(t, err, "%s must be safe", c.name)
		}
	}
}

func TestTrustPathAD009_WindowsRightsOwnFolder(t *testing.T) {
	users := "S-1-5-32-545"
	assert.NoError(t, EvalACE(true, 0, 0, 0x1200a9, users), "read and execute for users is fine")
	assert.Error(t, EvalACE(true, 0, 0, 0x2, users), "write data is refused on our own folder")
	assert.Error(t, EvalACE(true, 0, 0x08, 0x40000000, users), "inherit-only generic write is refused on our own folder")
	assert.NoError(t, EvalACE(true, 0, 0x08, 0x1f01ff, sidCreatorOwner), "creator owner is excepted")
	assert.NoError(t, EvalACE(true, 0, 0, 0x1f01ff, sidSystem), "system has full control")
	assert.NoError(t, EvalACE(true, 1, 0, 0x1f01ff, users), "deny entries are ignored")
	assert.Error(t, EvalACE(true, 5, 0, 0x1, users), "unknown allow type is unsafe")
}

func TestTrustPathAD009_WindowsRightsAncestor(t *testing.T) {
	users := "S-1-5-32-545"
	assert.NoError(t, EvalACE(false, 0, 0, 0x2|0x4|0x10|0x100, users), "users may create items in C:\\ProgramData")
	assert.Error(t, EvalACE(false, 0, 0, 0x10000, users), "delete is refused")
	assert.Error(t, EvalACE(false, 0, 0, 0x40, users), "delete child is refused")
	assert.Error(t, EvalACE(false, 0, 0, 0x40000, users), "write dac is refused")
	assert.NoError(t, EvalACE(false, 0, 0x08, 0x10000000, users), "inherit-only entries are skipped on ancestors")
	assert.True(t, TrustedOwner(sidTrustedInst))
	assert.False(t, TrustedOwner(users))
}
