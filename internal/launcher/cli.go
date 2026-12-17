package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// Exit codes (ADD 6.3 and SEC-012).
const (
	ExitOK          = 0
	ExitInternal    = 1
	ExitUsage       = 2
	ExitVerify      = 3
	ExitUnsafe      = 4
	ExitLocked      = 5
	ExitOlder       = 6
	ExitRolledBack  = 10
	ExitRefused     = 11
	ExitTimeout     = 12
	ExitUninstalled = 13
)

// Supported reports whether run, stage, wait and check work on this system.
func Supported() bool { return runtime.GOOS == "darwin" || runtime.GOOS == "windows" }

// Main is the whole program of cmd/riot-launcher.
func Main(args []string, stdout, stderr io.Writer, version string) int {
	if len(args) > 0 && (args[0] == "verify" || args[0] == "version") {
		cfg := Config{Version: version}
		return RunCLI(args, stdout, stderr, cfg, NewDeps(cfg, nil))
	}
	if !Supported() {
		fmt.Fprintln(stderr, "riot-launcher supports only macOS and Windows")
		return ExitInternal
	}
	layout, err := launchproto.DefaultLayout()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	if err := ownByAdministrators(); err != nil && len(args) > 0 && (args[0] == "run" || args[0] == "stage") {
		fmt.Fprintln(stderr, "warning: the owner of new files could not be set:", err)
	}
	cfg := ProductionConfig(layout, version)
	return RunCLI(args, stdout, stderr, cfg, NewDeps(cfg, nil))
}

// RunCLI runs one command line against a configuration. Tests call it with
// their own layout and collaborators.
func RunCLI(args []string, stdout, stderr io.Writer, cfg Config, d Deps) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: riot-launcher run|verify|version|check|stage|wait")
		return ExitUsage
	}
	switch args[0] {
	case "run":
		return runCmd(stderr, cfg, d)
	case "verify":
		return verifyCmd(args[1:], stdout, stderr, d)
	case "version":
		return versionCmd(args[1:], stdout, stderr, cfg)
	case "check":
		return checkCmd(args[1:], stdout, stderr, cfg, d)
	case "stage":
		return stageCmd(args[1:], stdout, stderr, cfg, d)
	case "wait":
		return waitCmd(args[1:], stdout, stderr, cfg, d)
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	return ExitUsage
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func runCmd(stderr io.Writer, cfg Config, d Deps) int {
	l := cfg.Layout
	release, err := acquireLock(l.StatePath(launchproto.FileLock))
	if err != nil {
		if errors.Is(err, errLocked) {
			fmt.Fprintln(stderr, "another launcher is running")
			return ExitLocked
		}
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	defer release()
	if err := initGroup(); err != nil {
		fmt.Fprintln(stderr, "warning:", err)
	}
	logw := NewRotatingLog(l.LauncherLog(), cfg.LogMaxBytes, func() error {
		return trustpath.Check([]string{l.LogDir}, trustpath.Options{})
	})
	defer logw.Close()
	d.Log = slog.New(slog.NewJSONHandler(logw, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d.Log.Info("launcher started", "version", cfg.Version)
	if err := NewEngine(cfg, d).Run(ctx); err != nil {
		d.Log.Error("launcher stopped", "error", err)
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	return ExitOK
}

func readSigned(dir string) (list, sig []byte, err error) {
	list, err = launchproto.ReadBounded(filepath.Join(dir, launchproto.FileChecksums), launchproto.MaxMetaBytes)
	if err != nil {
		return nil, nil, err
	}
	sig, err = launchproto.ReadBounded(filepath.Join(dir, launchproto.FileSignature), launchproto.MaxMetaBytes)
	return list, sig, err
}

func fileSHA(path string) (string, error) {
	data, err := launchproto.ReadBounded(path, launchproto.MaxAgentBytes)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:]), nil
}

// verifyCmd checks the signature and the hashes of launcher, agent and the
// script file (AD-013).
func verifyCmd(args []string, stdout, stderr io.Writer, d Deps) int {
	fs := newFlags("verify", stderr)
	dir := fs.String("dir", "", "folder with checksums.txt, its signature and the assets")
	agentAsset := fs.String("agent-asset", "", "agent asset name")
	launcherAsset := fs.String("launcher-asset", "", "launcher asset name")
	scriptFile := fs.String("script-file", "", "path of the script file")
	scriptAsset := fs.String("script-asset", "", "script asset name")
	if fs.Parse(args) != nil || *dir == "" || *agentAsset == "" || *launcherAsset == "" || *scriptFile == "" || *scriptAsset == "" {
		return ExitUsage
	}
	list, sig, err := readSigned(*dir)
	if err != nil {
		fmt.Fprintln(stderr, "error: checksum list or signature unreadable:", err)
		return ExitVerify
	}
	pub, err := d.PublicKey()
	if err != nil {
		fmt.Fprintln(stderr, "error: no usable release key:", err)
		return ExitVerify
	}
	if err := releasekey.VerifySignature(pub, list, sig); err != nil {
		fmt.Fprintln(stderr, "error: signature invalid:", err)
		return ExitVerify
	}
	for _, it := range []struct{ path, asset string }{
		{filepath.Join(*dir, *agentAsset), *agentAsset},
		{filepath.Join(*dir, *launcherAsset), *launcherAsset},
		{*scriptFile, *scriptAsset},
	} {
		want, err := releasekey.ExpectedChecksum(list, it.asset)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitVerify
		}
		got, err := fileSHA(it.path)
		if err != nil || !strings.EqualFold(got, want) {
			fmt.Fprintf(stderr, "error: %s does not match the signed list\n", it.asset)
			return ExitVerify
		}
	}
	fmt.Fprintln(stdout, "verified")
	return ExitOK
}

func versionCmd(args []string, stdout, stderr io.Writer, cfg Config) int {
	fs := newFlags("version", stderr)
	agentPath := fs.String("agent", "", "read the embedded version of this agent file")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if *agentPath == "" {
		fmt.Fprintln(stdout, cfg.Version)
		return ExitOK
	}
	data, err := launchproto.ReadBounded(*agentPath, launchproto.MaxAgentBytes)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	v, err := EmbeddedVersion(data)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	fmt.Fprintln(stdout, v)
	return ExitOK
}

// checkCmd applies AD-009. With --before-install a missing item is fine and an
// existing one must pass (SEC-001).
func checkCmd(args []string, stdout, stderr io.Writer, cfg Config, d Deps) int {
	fs := newFlags("check", stderr)
	before := fs.Bool("before-install", false, "a missing item is fine, an existing one must pass")
	if fs.Parse(args) != nil {
		return ExitUsage
	}
	if err := d.Trust(trustpath.Options{BeforeInstall: *before}); err != nil {
		var v *trustpath.Violation
		if errors.As(err, &v) {
			fmt.Fprintf(stdout, "unsafe: %s: %s\n", v.Path, v.Reason)
		} else {
			fmt.Fprintf(stdout, "unsafe: %v\n", err)
		}
		return ExitUnsafe
	}
	fmt.Fprintln(stdout, "safe")
	return ExitOK
}
