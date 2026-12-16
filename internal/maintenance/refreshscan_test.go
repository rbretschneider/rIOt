package maintenance

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// cleanRefreshOutput is what a complete apt-get update prints: hits, gets,
// ignored optional files and ordinary warnings.
const cleanRefreshOutput = "Hit:1 http://deb.example.invalid/debian trixie InRelease\n" +
	"Get:2 http://security.example.invalid/debian-security trixie-security InRelease [43.4 kB]\n" +
	"Ign:3 http://deb.example.invalid/debian trixie/main amd64 Contents-deb\n" +
	"Fetched 43.4 kB in 1s (60.1 kB/s)\n" +
	"Reading package lists...\n" +
	"W: Skipping acquire of configured file 'main/binary-i386/Packages' as repository does not support architecture 'i386'\n" +
	"N: Repository 'x' changed its 'Version' value\n"

func TestScanRefresh_PD_AC067_CompleteRefreshHasNoFailure(t *testing.T) {
	if reason := ScanRefresh(CommandResult{Output: cleanRefreshOutput}, nil); reason != "" {
		t.Errorf("[AC-067] a complete refresh was reported as failed: %q", reason)
	}
	if reason := ScanRefresh(CommandResult{}, nil); reason != "" {
		t.Errorf("[AC-067] an empty refresh output with exit 0 was reported as failed: %q", reason)
	}
}

func TestScanRefresh_PD_AC067_EachMarkerWithExitZero(t *testing.T) {
	markers := []string{
		"Err:2 http://127.0.0.1:9/debian trixie InRelease",
		"E: Failed to fetch http://127.0.0.1:9/debian/dists/trixie/InRelease",
		"W: Failed to fetch http://127.0.0.1:9/debian/dists/trixie/InRelease  Connection failed",
		"W: Some index files failed to download. They have been ignored, or old ones used instead.",
		"W: An error occurred during the signature verification. The repository is not updated and the previous index files will be used.",
	}
	for _, line := range markers {
		out := cleanRefreshOutput + line + "\n"
		if reason := ScanRefresh(CommandResult{Output: out}, nil); reason != refreshFailureMarker {
			t.Errorf("[AC-067][C10] exit 0 with the line %q gave reason %q, want %q", line, reason, refreshFailureMarker)
		}
	}
}

func TestScanRefresh_PD_AC067_NewMessageStyleSpelling(t *testing.T) {
	// APT::Output-Version "30" replaces "W:" and "E:" by "Warning:" and "Error:".
	markers := []string{
		"Error: Failed to fetch http://127.0.0.1:9/debian/dists/trixie/InRelease",
		"Warning: Failed to fetch http://127.0.0.1:9/debian/dists/trixie/InRelease  Connection failed",
		"Warning: Some index files failed to download. They have been ignored, or old ones used instead.",
		"Warning: An error occurred during the signature verification. The repository is not updated and the previous index files will be used.",
	}
	for _, line := range markers {
		out := "Hit:1 http://deb.example.invalid/debian trixie InRelease\n" + line + "\n"
		if reason := ScanRefresh(CommandResult{Output: out}, nil); reason != refreshFailureMarker {
			t.Errorf("[AC-067][C24] exit 0 with the line %q gave reason %q, want %q", line, reason, refreshFailureMarker)
		}
	}
}

func TestScanRefresh_PD_AC067_MarkerPlacement(t *testing.T) {
	cases := map[string]string{
		"first line":                    "Err:1 http://127.0.0.1:9/debian trixie InRelease\nHit:2 x\n",
		"last line without newline":     "Hit:1 x\nE: Some error",
		"indented":                      "Hit:1 x\n   Err:2 http://127.0.0.1:9 trixie InRelease\n",
		"after a carriage return":       "Hit:1 x\rErr:2 http://127.0.0.1:9 trixie InRelease\r\n",
		"windows line ends":             "Hit:1 x\r\nW: Failed to fetch y\r\n",
		"marker after a very long line": strings.Repeat("a", 100_000) + "\nErr:9 z\n",
	}
	for name, out := range cases {
		if reason := ScanRefresh(CommandResult{Output: out}, nil); reason != refreshFailureMarker {
			t.Errorf("[AC-067][C10] %s: reason %q, want %q", name, reason, refreshFailureMarker)
		}
	}
}

func TestScanRefresh_PD_AC067_MarkerMustStartTheLine(t *testing.T) {
	// A repository name or a URL may contain these words. Only a line that starts
	// with a marker is one, so a hostile text cannot be told apart from an
	// ordinary hit by anything but its start.
	out := "Hit:1 http://x.example.invalid/Err:2 E: W: Failed to fetch\n" +
		"Get:2 http://y.example.invalid/Warning: Failed to fetch\n" +
		"Reading package lists... Error: not at the start\n" +
		"Errata: not a marker\n" +
		"Errors: not a marker either\n" +
		"Error without a colon\n"
	if reason := ScanRefresh(CommandResult{Output: out}, nil); reason != "" {
		t.Errorf("[AC-067] a marker in the middle of a line, or a near miss, was counted: %q", reason)
	}
}

func TestScanRefresh_PD_AC067_ExitAndInterruptionAreFailures(t *testing.T) {
	cases := map[string]struct {
		res CommandResult
		err error
	}{
		"error from the runner":       {CommandResult{Output: cleanRefreshOutput}, errors.New("package process failed")},
		"non-zero exit without err":   {CommandResult{Output: cleanRefreshOutput, ExitCode: 100}, nil},
		"interrupted without err":     {CommandResult{Output: cleanRefreshOutput, Interrupted: true}, nil},
		"cut output with a clean log": {CommandResult{Output: cleanRefreshOutput, Truncated: true}, nil},
	}
	for name, c := range cases {
		if reason := ScanRefresh(c.res, c.err); reason == "" {
			t.Errorf("[AC-067][C10] %s was reported as a complete refresh", name)
		}
	}
	if reason := ScanRefresh(CommandResult{Truncated: true}, nil); reason != refreshFailureCutOutput {
		t.Errorf("[AC-067] cut output gave reason %q, want %q", reason, refreshFailureCutOutput)
	}
}

func TestScanRefresh_PD_AC067_ScanIsBoundedByTheOutputLimit(t *testing.T) {
	// The runner never returns more than MaxOutputBytes; the scan must stay fast
	// on that much text made of one-byte lines.
	out := strings.Repeat("\n", MaxOutputBytes)
	start := time.Now()
	if reason := ScanRefresh(CommandResult{Output: out}, nil); reason != "" {
		t.Fatalf("[AC-067] empty lines were reported as a failure: %q", reason)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("[AC-067] scanning %d bytes took %v", len(out), elapsed)
	}
}
