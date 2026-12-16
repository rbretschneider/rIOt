package maintenance

import "strings"

// Refresh failure markers (PATCH-DASH-001 AD-007, SEC-007, SEC-022).
//
// apt-get update exits 0 after a partial failure unless it is given
// APT::Update::Error-Mode=any, and the helper's own refresh arguments must not
// change. So the output is read as well as the exit status.
//
// Both spellings of each marker are listed: with APT::Output-Version "30" apt 3
// prints "Warning:" and "Error:" where it prints "W:" and "E:" otherwise, and a
// host can set that in its own configuration. "Err:" is the per-index line and
// has no other spelling. Prefix matching is intentional: a false marker only
// leaves the lists looking older than they are, a missed one makes old lists
// look fresh.
var refreshFailurePrefixes = []string{
	"Err:",
	"E:",
	"Error:",
	"W: Failed to fetch",
	"W: Some index files failed",
	"W: An error occurred during the signature verification",
	"Warning: Failed to fetch",
	"Warning: Some index files failed",
	"Warning: An error occurred during the signature verification",
}

// Reasons returned by ScanRefresh. They are for tests and for the journal-style
// summary, never part of a stored record.
const (
	refreshFailureExit      = "non-zero exit"
	refreshFailureCutOutput = "output cut"
	refreshFailureMarker    = "failure line"
)

// listAgeNotReset is the one line a failed refresh leaves in the record output.
const listAgeNotReset = "\n[lists_stamp] a package list failed; list age not reset\n"

// ScanRefresh decides whether one package list refresh was complete. It returns
// "" for a complete refresh, otherwise the reason it was not. A refresh is not
// complete when the command failed or was interrupted, when its output was cut
// (a marker may be in the part that was dropped), or when any output line
// starts with one of the failure markers. The scan is linear in the output,
// which the runner already bounds to MaxOutputBytes.
func ScanRefresh(res CommandResult, runErr error) string {
	if runErr != nil || res.ExitCode != 0 || res.Interrupted {
		return refreshFailureExit
	}
	if res.Truncated {
		return refreshFailureCutOutput
	}
	rest := res.Output
	for rest != "" {
		line := rest
		// A carriage return also ends a line: apt redraws progress with one.
		if i := strings.IndexAny(rest, "\r\n"); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = ""
		}
		line = strings.TrimLeft(line, " \t")
		for _, prefix := range refreshFailurePrefixes {
			if strings.HasPrefix(line, prefix) {
				return refreshFailureMarker
			}
		}
	}
	return ""
}
