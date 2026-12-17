package launchproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilesAC017_AtomicWriteAndStrictRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.json")
	st := State{Version: 1, State: StateIdle}
	require.NoError(t, WriteJSON(p, &st))
	var got State
	require.NoError(t, ReadJSON(p, &got))
	assert.Equal(t, st, got)
	entries, _ := os.ReadDir(dir)
	assert.Len(t, entries, 1, "no temp file is left after a write")

	require.NoError(t, os.WriteFile(p, []byte(`{"version":1,"state":"idle","bogus":1}`), 0o600))
	assert.Error(t, ReadJSON(p, &got), "unknown fields are refused")
	require.NoError(t, os.WriteFile(p, []byte(`{"version":1}{"x":1}`), 0o600))
	assert.Error(t, ReadJSON(p, &got), "trailing data is refused")
}

func TestFilesAC007_BoundedRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "big")
	require.NoError(t, os.WriteFile(p, make([]byte, MaxStateFileBytes+1), 0o600))
	var s State
	assert.ErrorIs(t, ReadJSON(p, &s), ErrTooLarge)
	_, err := ReadBounded(p, 10)
	assert.ErrorIs(t, err, ErrTooLarge)
}

func TestFilesSEC004_LinksAreNotFollowed(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "t")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))
	link := filepath.Join(dir, "l")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not permitted here: ", err)
	}
	_, err := ReadBounded(link, 10)
	assert.ErrorIs(t, err, ErrNotRegular)
	_, err = ReadBounded(dir, 10)
	assert.ErrorIs(t, err, ErrNotRegular, "a folder is not a regular file")
}

func TestProtoAC004_MessagesAndValidation(t *testing.T) {
	tok, words := SplitMessage(Message(TokHashMismatch, "the file changed"))
	assert.Equal(t, TokHashMismatch, tok)
	assert.Equal(t, "the file changed", words)
	tok, _ = SplitMessage("Something: else")
	assert.Empty(t, tok)
	assert.True(t, IsTrialToken(TokCrashed))
	assert.False(t, IsTrialToken(TokHashMismatch))

	p := Pending{Version: 1, ID: NewID(), Origin: OriginAuto, TargetVersion: "2.91.0",
		SHA256: strings.Repeat("a", 64), RequestedAt: time.Now()}
	assert.Empty(t, p.Validate())
	p.TargetVersion = "v2.91"
	assert.NotEmpty(t, p.Validate())
	p.TargetVersion = "2.91.0"
	p.SHA256 = strings.Repeat("A", 64)
	assert.NotEmpty(t, p.Validate(), "upper-case hex is refused")
}

func TestProtoAC037_ConfirmClamp(t *testing.T) {
	assert.Equal(t, 120, ClampConfirmSeconds(OriginAuto, 1))
	assert.Equal(t, 420, ClampConfirmSeconds(OriginCommand, 9999))
	assert.Equal(t, 300, ClampConfirmSeconds(OriginInstall, 0))
	assert.Equal(t, 240, ClampConfirmSeconds(OriginAuto, 240))
}
