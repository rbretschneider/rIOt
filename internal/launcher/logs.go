package launcher

import (
	"io"
	"os"
	"sync"
)

// RotatingLog is a log file of at most max bytes plus one old file `.1` of the
// same bound (NFR-004). It never follows links, creates files with mode 0600
// and drops a line instead of failing: a log problem must not stop the agent
// (SEC-006). dirOK is asked before every open and rotation.
type RotatingLog struct {
	path  string
	max   int64
	dirOK func() error

	mu   sync.Mutex
	f    *os.File
	size int64
}

// NewRotatingLog returns a log; nothing is opened before the first write.
func NewRotatingLog(path string, max int64, dirOK func() error) *RotatingLog {
	return &RotatingLog{path: path, max: max, dirOK: dirOK}
}

// Write always reports success. A line that cannot be stored is dropped.
func (l *RotatingLog) Write(p []byte) (int, error) {
	n := len(p)
	if int64(len(p)) > l.max {
		p = p[len(p)-int(l.max):]
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.size+int64(len(p)) > l.max {
		l.rotateLocked()
	}
	if l.f == nil && !l.openLocked() {
		return n, nil
	}
	if w, err := l.f.Write(p); err != nil {
		l.f.Close()
		l.f = nil
	} else {
		l.size += int64(w)
	}
	return n, nil
}

func (l *RotatingLog) openLocked() bool {
	if l.dirOK != nil && l.dirOK() != nil {
		return false
	}
	if li, err := os.Lstat(l.path); err == nil {
		if !li.Mode().IsRegular() {
			return false
		}
		if li.Size() > l.max {
			l.rotateLocked()
			// When the rotation fails (the old file is held open, for example) the
			// bound wins over the old lines.
			if li, err := os.Lstat(l.path); err == nil && li.Size() > l.max && os.Truncate(l.path, 0) != nil {
				return false
			}
		}
	}
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return false
	}
	l.f, l.size = f, fi.Size()
	return true
}

func (l *RotatingLog) rotateLocked() {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
	if l.dirOK != nil && l.dirOK() != nil {
		return
	}
	if li, err := os.Lstat(l.path); err != nil || !li.Mode().IsRegular() {
		return
	}
	_ = os.Remove(l.path + ".1") // removes a link itself, never its target
	_ = os.Rename(l.path, l.path+".1")
}

// Close closes the file.
func (l *RotatingLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		err := l.f.Close()
		l.f = nil
		return err
	}
	return nil
}

// drain copies r to w until r ends. It never stops on a write error, so the
// writer of r (the agent) is never blocked by a log problem.
func drain(r io.Reader, w io.Writer) {
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}
