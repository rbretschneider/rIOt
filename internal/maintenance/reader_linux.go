//go:build linux

package maintenance

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
)

// The bounded reader of the plan library (PATCH-DASH-001 AD-002, AD-004, ADD
// 12.4 rules 4 and 6). It runs one command from the fixed lists of planargv.go
// and returns stdout and stderr apart, each with its own size cap, under a
// timeout and a kill grace of its own. The merged capture of the existing
// runner is not used for anything that is parsed (rule 4): it mixes the two
// streams and cuts the middle.

// captureBytes bounds the merged capture that runProcessSpec keeps and this
// reader never looks at.
const captureBytes = 2048

// boundedBuffer keeps the first limit bytes and marks the stream cut after
// that. It always accepts its input, so the child never blocks on a full pipe.
type boundedBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
	cut   bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.limit - len(b.buf)
	if room < len(p) {
		b.cut = true
		if room > 0 {
			b.buf = append(b.buf, p[:room]...)
		}
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *boundedBuffer) text() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf), b.cut
}

// sinkWriter forwards to the caller's sink and remembers its first error, which
// is returned to exec so that the command ends.
type sinkWriter struct {
	mu  sync.Mutex
	w   io.Writer
	err error
}

func (s *sinkWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.w.Write(p)
	if err != nil {
		s.err = err
	}
	return n, err
}

func (s *sinkWriter) fault() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// runPlanCommand runs one command if allowed(path, args) says it is exactly one
// of the fixed commands of the plan. A nil allowed refuses everything. The
// descriptors in spec.Files are closed before it returns, on every path.
//
// A non-zero exit, a timeout and a cut stream are reported in PlanOutput, not as
// an error; the parsers refuse them. An error means the command did not run to
// an end that can be told apart: it could not start, the sink failed, or ctx was
// cancelled.
func runPlanCommand(ctx context.Context, allowed func(path string, args []string) bool, spec planCommandSpec) (PlanOutput, error) {
	defer closeFiles(spec.Files)
	if allowed == nil || !allowed(spec.Command.Path, spec.Command.Args) {
		return PlanOutput{}, errors.New("command is outside the fixed plan")
	}
	lim := spec.Limits
	if lim.Timeout <= 0 || lim.Grace <= 0 {
		return PlanOutput{}, errors.New("a plan command needs a timeout and a kill grace")
	}
	if lim.StdoutBytes <= 0 {
		lim.StdoutBytes = MaxSimulationBytes
	}
	if lim.StderrBytes <= 0 {
		lim.StderrBytes = MaxSimulationErrBytes
	}
	runCtx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	stdout := &boundedBuffer{limit: lim.StdoutBytes}
	stderr := &boundedBuffer{limit: lim.StderrBytes}
	var outW io.Writer = stdout
	var sink *sinkWriter
	if spec.Sink != nil {
		sink = &sinkWriter{w: spec.Sink}
		outW = sink
	}
	res, err := runProcessSpec(runCtx, processSpec{
		path: spec.Command.Path, args: spec.Command.Args, grace: lim.Grace, limit: captureBytes,
		stdout: outW, stderr: stderr, extraFiles: spec.Files,
	})
	out := PlanOutput{ExitCode: res.ExitCode, Interrupted: res.Interrupted || res.GateErr != nil}
	out.Stderr, out.StderrCut = stderr.text()
	if sink == nil {
		out.Stdout, out.StdoutCut = stdout.text()
	}
	out.TimedOut = out.Interrupted && ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded)
	if sink != nil && sink.fault() != nil {
		return out, sink.fault()
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, ctxErr
	}
	if err != nil {
		var exit *exec.ExitError
		if !out.Interrupted && !errors.As(err, &exit) {
			return out, err
		}
	}
	return out, nil
}

const (
	extendedStatesPath = "/var/lib/apt/extended_states"
	osReleasePath      = "/etc/os-release"
	osReleaseFallback  = "/usr/lib/os-release"
)

// readAutoMarks reads /var/lib/apt/extended_states. A missing file means that
// no package is automatic; any other fault is an error, which is R16 before the
// install (AD-004).
func readAutoMarks(native string) (*autoMarks, error) {
	return readAutoMarksAt(extendedStatesPath, native)
}

func readAutoMarksAt(path, native string) (*autoMarks, error) {
	text, err := readExtendedStatesTextAt(path)
	if err != nil {
		return nil, err
	}
	return parseExtendedStates(text, native)
}

// readExtendedStatesTextAt is the text of the marks file; a missing file is "".
func readExtendedStatesTextAt(path string) (string, error) {
	data, err := readSafeMode(path, MaxExtendedStatesBytes, 0, -1, 0644)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", refuse(PlanRefusePlanUnverified, "extended_states cannot be read: %v", err)
	}
	return string(data), nil
}

// readOSRelease reads /etc/os-release, which is usually a link to
// /usr/lib/os-release. The link is not followed: when /etc/os-release is not a
// plain root-owned file, the file it names by convention is read instead.
func readOSRelease() (osRelease, error) {
	return readOSReleaseAt(osReleasePath, osReleaseFallback)
}

func readOSReleaseAt(path, fallback string) (osRelease, error) {
	text, err := readOSReleaseTextAt(path, fallback)
	if err != nil {
		return osRelease{}, err
	}
	return parseOSRelease(text)
}

// readOSReleaseTextAt is the text of os-release; the fallback is read only when
// the file is missing or is the usual link (S8-12).
func readOSReleaseTextAt(path, fallback string) (string, error) {
	data, err := readSafeMode(path, MaxOSReleaseBytes, 0, -1, 0644)
	if err != nil && osReleaseMayFallBack(path, err) {
		data, err = readSafeMode(fallback, MaxOSReleaseBytes, 0, -1, 0644)
	}
	if err != nil {
		return "", r13("os-release cannot be read: %v", err)
	}
	return string(data), nil
}

// osReleaseLinkTarget is what Debian, Ubuntu and Raspberry Pi OS link
// /etc/os-release to.
const osReleaseLinkTarget = "../usr/lib/os-release"

// osReleaseMayFallBack is true when the file is missing or is the usual link. Any
// other fault (a file of another owner, a link elsewhere, a directory, too large)
// is not a reason to read another file: it is R13 (S8-12).
func osReleaseMayFallBack(path string, err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr != nil {
			return errors.Is(lerr, os.ErrNotExist)
		}
	}
	target, lerr := os.Readlink(path)
	return lerr == nil && target == osReleaseLinkTarget
}
