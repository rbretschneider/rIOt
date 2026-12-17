package maintenance

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What the worker of the installing modes needs from the library besides the steps
// (PATCH-DASH-001 slice 9). These are small, pure and bounded. None of them runs a
// command or takes a list of strings as tokens.

// ConfirmsInstall reports whether v is the proof that Verify returned in this
// section, and the section is still open. Nil, an empty value, a value of another
// section and a closed section are never a proof, so "installed" can be written
// only where the section confirms it (S8-01, QA8).
func (s *Section) ConfirmsInstall(v *VerifiedInstall) bool {
	return v != nil && v.sec != nil && s.own(v.sec) == nil && s.installed
}

// NotCompared counts the installed packages that the Raspberry Pi repository
// rebuilt (a version with "+rpt") and that a counted list names. The Debian
// security version of such a package sorts below the rebuilt one, so the lists
// cannot be compared with it, and a result must say so (AD-003).
func (l *SecurityLists) NotCompared() int {
	if l == nil || l.fp == nil || l.counted == nil {
		return 0
	}
	n := 0
	seen := map[string]bool{}
	for _, p := range l.fp.cs.state.Installed() {
		if strings.Contains(p.Version, "+rpt") && len(l.counted.byName[p.Name]) > 0 && !seen[p.Name] {
			seen[p.Name] = true
			n++
		}
	}
	return n
}

// DroppedSources names the sources of the lists that matched the archive but did
// not count, for "Not counted as security: ...". It is "" when none was dropped.
func (l *SecurityLists) DroppedSources() string {
	if l == nil {
		return ""
	}
	return formatSources(l.selection.Dropped)
}

// DroppedCount is the number of lists that matched the archive but did not count.
func (l *SecurityLists) DroppedCount() int {
	if l == nil {
		return 0
	}
	return len(l.selection.Dropped)
}

// SettleRefreshPlan reads the output of RefreshLists by the one rule of AD-007: a
// refresh is complete only if it exited 0, in time, uncut, and printed no failure
// marker on either stream (apt prints "Err:" on stdout and the warnings on
// stderr). A refresh that was not complete puts both list times back, whatever the
// cause, and returns the line for the record. It is the rule that the existing
// refresh uses; RefreshLists tests only the exit code.
func SettleRefreshPlan(restore func(ListAge) error, before ListAge, beforeErr error, out PlanOutput, runErr error) (complete bool, note string) {
	res := CommandResult{
		Output:      out.Stdout + "\n" + out.Stderr,
		ExitCode:    out.ExitCode,
		Interrupted: out.Interrupted || out.TimedOut,
		Truncated:   out.StdoutCut || out.StderrCut,
	}
	return settleRefresh(restore, before, beforeErr, res, runErr)
}

// SanitizeRecordText makes text from apt, from an archive or from a package name
// fit for a record, the journal and an event: it keeps valid UTF-8 and drops every
// control character except the line end and the tab, every format character
// (which holds the bidirectional controls and the zero-width ones) and the line
// and paragraph separators. A carriage return becomes a line end, because apt
// redraws its progress with one.
func SanitizeRecordText(s string) string {
	s = strings.ToValidUTF8(s, "?")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r':
			b.WriteByte('\n')
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || r == utf8.RuneError:
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BoundedRecordText sanitizes s and cuts it to at most n bytes at a character
// boundary.
func BoundedRecordText(s string, n int) string {
	return boundedText(SanitizeRecordText(s), n)
}

// AppendRecordOutput appends next, sanitized, to old and keeps the result within
// limit bytes, cutting the middle with the marker of the existing records.
func AppendRecordOutput(old, next string, limit int) string {
	out, _ := appendBoundedLimit(old, SanitizeRecordText(next), false, limit)
	return out
}

// LaterOfClock is the one rule for every time written into a record: the later of
// the clock and the start of the run (AD-006 "Closing a record").
func LaterOfClock(now, started time.Time) time.Time { return laterOfClock(now, started) }

// validateInstallFields checks the fields of the installing modes. Check now has
// none of them. Every package token, architecture and version that a record holds
// passes the grammar of root's own parsers (SEC-012), so text from apt can never
// make a record that the agent or the dashboard would show unchecked.
func (r PlanRecord) validateInstallFields() error {
	if r.Mode != PlanModeSecurityOnly {
		if r.Step != "" || r.Plan != nil || r.Difference != nil || r.LeftOutCount != 0 || r.LeftOutNames != nil || r.ListsDropped != 0 || r.NotCompared != 0 {
			return errors.New("plan record carries a field of another mode")
		}
		return nil
	}
	if len(r.Plan) > MaxPlanItems || len(r.Difference) > MaxPlanDifference || len(r.LeftOutNames) > MaxLeftOutNames {
		return errors.New("plan record lists are too long")
	}
	for _, n := range []int{r.LeftOutCount, r.ListsDropped, r.NotCompared} {
		if n < 0 || n > maxPlanCount {
			return errors.New("plan record count out of range")
		}
	}
	if len(r.LeftOutNames) > r.LeftOutCount {
		return errors.New("plan record names more left-out packages than it counts")
	}
	for _, name := range r.LeftOutNames {
		if !ValidPackageName(name) {
			return errors.New("plan record holds an invalid left-out name")
		}
	}
	for _, item := range r.Plan {
		if !ValidToken(item.Token) || (item.Arch != "" && !ValidArch(item.Arch)) ||
			(item.Before != "" && !ValidPackageVersion(item.Before)) || !ValidPackageVersion(item.After) {
			return errors.New("plan record holds an invalid plan item")
		}
	}
	for _, item := range r.Difference {
		if !ValidToken(item.Token) || (item.Arch != "" && !ValidArch(item.Arch)) ||
			(item.Before != "" && !ValidPackageVersion(item.Before)) || (item.After != "" && !ValidPackageVersion(item.After)) {
			return errors.New("plan record holds an invalid difference item")
		}
	}
	return nil
}
