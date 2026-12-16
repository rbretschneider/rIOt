package launchproto

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// hold opens path without sharing anything and releases it after d.
func hold(t *testing.T, path string, d time.Duration) (released chan struct{}) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	require.NoError(t, err)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	require.NoError(t, err)
	released = make(chan struct{})
	go func() {
		time.Sleep(d)
		windows.CloseHandle(h)
		close(released)
	}()
	return released
}

// A scanner or a reader that holds a state file for a moment must neither lose
// a write nor make a good file look unreadable.
func TestLaunchprotoAD005_HeldFileIsRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, WriteJSON(path, map[string]int{"a": 1}))

	done := hold(t, path, 300*time.Millisecond)
	require.NoError(t, WriteJSON(path, map[string]int{"a": 2}), "the rename waits for the holder")
	<-done

	done = hold(t, path, 300*time.Millisecond)
	var got map[string]int
	require.NoError(t, ReadJSON(path, &got), "the read waits for the holder")
	<-done
	assert.Equal(t, 2, got["a"])
}

func TestLaunchprotoAD005_PermanentlyHeldFileEndsInBoundedTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, WriteJSON(path, map[string]int{"a": 1}))
	done := hold(t, path, 4*time.Second)
	start := time.Now()
	err := WriteJSON(path, map[string]int{"a": 2})
	require.Error(t, err)
	assert.True(t, IsBusy(err))
	assert.Less(t, time.Since(start), 3*time.Second)
	_, serr := os.Stat(filepath.Join(filepath.Dir(path), ".state.json.tmp"))
	assert.ErrorIs(t, serr, os.ErrNotExist, "no temp file stays")
	<-done
}
