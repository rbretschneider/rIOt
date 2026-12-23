package launcher

import (
	"io"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

const stopGrace = 20 * time.Second

// osProc is a real agent process. The launcher holds its stdin pipe: the end of
// the pipe is the agent's signal to stop, and it ends the agent if the launcher
// dies (AD-008).
type osProc struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan struct{}
	code  atomic.Int32
}

// startProcess returns the production Starter. Agent output goes to a bounded
// log; a log problem never blocks the agent.
func startProcess(cfg Config) Starter {
	l := cfg.Layout
	agentLog := NewRotatingLog(l.AgentLog(), cfg.LogMaxBytes, func() error {
		return trustpath.Check([]string{l.LogDir}, trustpath.Options{})
	})
	return func(spec ProcSpec) (Process, error) { return spawn(spec, agentLog) }
}

func spawn(spec ProcSpec, out io.Writer) (Process, error) {
	cmd := exec.Command(spec.Path, "-config", spec.ConfigPath)
	cmd.Env = spec.Env
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &osProc{cmd: cmd, stdin: in, done: make(chan struct{})}
	p.code.Store(-1)
	adopt(cmd.Process)
	go func() {
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			p.code.Store(int32(cmd.ProcessState.ExitCode()))
		}
		close(p.done)
	}()
	return p, nil
}

func (p *osProc) PID() int { return p.cmd.Process.Pid }

func (p *osProc) Exited() (int, bool) {
	select {
	case <-p.done:
		return int(p.code.Load()), true
	default:
		return 0, false
	}
}

func (p *osProc) Stop() {
	_ = p.stdin.Close()
	terminate(p.cmd.Process)
	select {
	case <-p.done:
		return
	case <-time.After(stopGrace):
	}
	_ = p.cmd.Process.Kill()
	<-p.done
}
