package maintenance

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// History rotation and the run count (PATCH-DASH-001 AD-006). Everything here
// is pure: reading and deleting files is rotate_linux.go.

// HistoryClass says what a finished run is worth keeping.
type HistoryClass int

const (
	// ClassPatch holds every record that is not provably quiet. Quiet runs can
	// push out at most one of them, and only when 16 were there.
	ClassPatch HistoryClass = iota
	// ClassQuiet holds the runs that provably did nothing.
	ClassQuiet
)

func (c HistoryClass) String() string {
	if c == ClassQuiet {
		return "quiet"
	}
	return "patch"
}

// RotationLimits say what may be left in a history directory when a run starts.
// The run then adds its own record.
type RotationLimits struct {
	PatchRecords int
	PatchBytes   int64
	QuietRecords int
	QuietBytes   int64
}

// ExistingHistoryLimits are the limits of /var/lib/riot-maintenance. After a run
// at most HistoryRecordsAfterRun records and HistoryBytesAfterRun bytes remain,
// whatever the run limit is, so an older helper still completes three runs.
func ExistingHistoryLimits() RotationLimits {
	return RotationLimits{PatchRecords: HistoryPatchRecords, PatchBytes: HistoryPatchBytes, QuietRecords: HistoryQuietRecords, QuietBytes: HistoryQuietBytes}
}

// HistoryRecord is what the planner needs to know about one finished record.
type HistoryRecord struct {
	ID        string
	Mode      string
	Outcome   string
	StartedAt time.Time
	UpdatedAt time.Time
	Size      int64
	Class     HistoryClass
	// Pinned marks the archive of the command in current.json. It is never deleted.
	Pinned bool
}

// tempRecordName is the temporary name atomicWrite uses before the rename.
var tempRecordName = regexp.MustCompile(`^\.record-[0-9a-f]{32}$`)

// IsTempRecordName reports whether a directory entry has the form of a temporary
// file of atomicWrite. Directory readers skip these names.
func IsTempRecordName(name string) bool { return tempRecordName.MatchString(name) }

// TempFileGrace is how far a temporary file's time must lie from now before it
// may be deleted. A live one can exist while another process holds the lock:
// riot-agent-apply writes update.json without it.
const TempFileGrace = time.Hour

// StaleTempFile reports whether a temporary file is old enough to delete: its
// time lies more than TempFileGrace away from now, in either direction.
func StaleTempFile(modTime, now time.Time) bool {
	d := now.Sub(modTime)
	if d < 0 {
		d = -d
	}
	return d > TempFileGrace
}

// InRunWindow reports whether t is recent: it lies less than 60 minutes before
// or after now (S1-03). The same function decides which starts the run limit
// counts and which records the rotation protects, so the two cannot drift
// apart. Times 60 minutes or more away do not count, so a clock fault cannot
// block a host for long: a record counts for less than two hours of running time.
func InRunWindow(t, now time.Time) bool {
	return inWindow(t, now, RunWindow)
}

// InCheckWindow is the same rule with the 10 minutes of Check now (AD-007): a
// start less than CheckInterval before or after the clock counts.
func InCheckWindow(t, now time.Time) bool {
	return inWindow(t, now, CheckInterval)
}

// inWindow is the one comparison: t is within less than w of now, on either side.
func inWindow(t, now time.Time, w time.Duration) bool {
	return t.After(now.Add(-w)) && t.Before(now.Add(w))
}

// RunLimitWait is how long until fewer than limit of the starts are recent: the
// time at which the (n-limit+1)th oldest recent start stops counting. It is 0
// when fewer than limit are recent now. After a clock that went back it can be
// more than 60 minutes. It is an estimate for words, never a decision.
func RunLimitWait(starts []time.Time, now time.Time, limit int) time.Duration {
	var recent []time.Time
	for _, s := range starts {
		if InRunWindow(s, now) {
			recent = append(recent, s)
		}
	}
	if limit < 1 || len(recent) < limit {
		return 0
	}
	sort.Slice(recent, func(i, j int) bool { return recent[i].Before(recent[j]) })
	release := recent[len(recent)-limit].Add(RunWindow)
	if wait := release.Sub(now); wait > 0 {
		return wait
	}
	return 0
}

// CountRuns returns how many of the start times are recent (InRunWindow).
func CountRuns(starts []time.Time, now time.Time) int {
	n := 0
	for _, s := range starts {
		if InRunWindow(s, now) {
			n++
		}
	}
	return n
}

// ClassifyRecord decides whether a finished record is class Quiet: the run
// provably did nothing. All of these must hold, and any doubt means ClassPatch:
//   - the run was not interrupted and its output is complete;
//   - the [configure] section is empty, so dpkg --configure -a finished nothing;
//   - there is no [repair] section, so --fix-broken install did not run;
//   - no extra updater started;
//   - the line [upgrade] appears at most once, and never in a repair record;
//   - if it appears, its section holds at least one line that reads, as a whole,
//     "0 upgraded, 0 newly installed, 0 to remove and N not upgraded.";
//   - no line of the whole output, in any section, holds "A upgraded, B newly
//     installed" unless it reads as the line above, and no line holds
//     "N not fully installed or removed." (S1-04).
//
// Text in the output can only add lines, and every rule gets stricter with more
// lines, so text can move a record to class Patch and not to class Quiet. One
// exception remains: on a host whose apt prints no summary line (quiet "2" or
// newer), a package script that already runs as root can print the zero summary
// line itself and make its own run quiet (S1-07). The class is a record-keeping
// rule, not a barrier against root.
//
// A repair that configured or installed anything is therefore class Patch and
// cannot be pushed out by quiet runs (SEC-023).
func ClassifyRecord(r Record) HistoryClass {
	if !r.Terminal() || r.Outcome == "interrupted" || r.Interrupted || r.OutputTruncated ||
		r.HoldsReleased || r.HoldCleanupFailed || len(r.VersionChanges) > 0 {
		return ClassPatch
	}
	if r.AptOutcome == aptOutcomeInterrupt {
		return ClassPatch
	}
	for _, u := range r.ExtraUpdaters {
		if u.Outcome != UpdaterSkipped {
			return ClassPatch
		}
	}
	sections, headers := splitSections(r.Output)
	if _, ok := sections["repair"]; ok {
		return ClassPatch
	}
	if strings.TrimSpace(sections["configure"]) != "" {
		return ClassPatch
	}
	if headers["upgrade"] > 1 {
		return ClassPatch
	}
	if upgrade, ok := sections["upgrade"]; ok {
		if r.Mode == "repair" || !hasNothingSummary(upgrade) {
			return ClassPatch
		}
	}
	for _, line := range strings.Split(r.Output, "\n") {
		if upgradedLine.MatchString(line) && !nothingSummary.MatchString(line) {
			return ClassPatch
		}
		if notFullyInstalled.MatchString(line) {
			return ClassPatch
		}
	}
	return ClassQuiet
}

var sectionHeader = regexp.MustCompile(`^\[[a-z0-9_:-]+\]$`)

// upgradedLine finds apt's summary text anywhere in a line. nothingSummary is the
// one whole line that says nothing was done. notFullyInstalled finds the line
// apt adds when a package is half installed.
var (
	upgradedLine      = regexp.MustCompile(`[0-9]+ upgraded, [0-9]+ newly installed`)
	nothingSummary    = regexp.MustCompile(`^0 upgraded, 0 newly installed, 0 to remove and [0-9]+ not upgraded\.$`)
	notFullyInstalled = regexp.MustCompile(`[0-9]+ not fully installed or removed\.`)
)

// splitSections splits a record's output into its sections. The worker appends
// "\n[phase]\n" and the command's output for each step, so a header is a line
// that is exactly "[name]". The content of a name that occurs twice is joined,
// and headers counts how often each name occurred.
func splitSections(output string) (sections map[string]string, headers map[string]int) {
	sections, headers = map[string]string{}, map[string]int{}
	current := ""
	for _, line := range strings.Split(output, "\n") {
		if sectionHeader.MatchString(line) {
			current = line[1 : len(line)-1]
			headers[current]++
			if _, ok := sections[current]; !ok {
				sections[current] = ""
			}
			continue
		}
		if current != "" {
			sections[current] += line + "\n"
		}
	}
	return sections, headers
}

// hasNothingSummary reports whether an [upgrade] section holds at least one line
// that reads, as a whole, "0 upgraded, 0 newly installed, 0 to remove and N not
// upgraded." No such line is doubt, so it is false.
func hasNothingSummary(upgrade string) bool {
	for _, line := range strings.Split(upgrade, "\n") {
		if nothingSummary.MatchString(line) {
			return true
		}
	}
	return false
}

// PlanRotation chooses which records to delete so that a history directory holds
// at most the limits when a run starts. It never chooses a pinned record or one
// whose updated_at lies in the last 60 minutes. With quietOnly (Check now, which
// can only end in class Quiet) it touches only class Quiet. If a class could
// only be brought to its limit by deleting a protected record, it returns an
// error wrapping ErrHistoryFull and no victims: nothing is to be deleted at all.
//
// Order within a class: records dated in the future first, then the oldest
// started_at, then the command ID.
func PlanRotation(history []HistoryRecord, limits RotationLimits, now time.Time, quietOnly bool) ([]HistoryRecord, error) {
	var victims []HistoryRecord
	classes := []HistoryClass{ClassQuiet}
	if !quietOnly {
		classes = append(classes, ClassPatch)
	}
	for _, class := range classes {
		maxRecords, maxBytes := limits.PatchRecords, limits.PatchBytes
		if class == ClassQuiet {
			maxRecords, maxBytes = limits.QuietRecords, limits.QuietBytes
		}
		var members, deletable []HistoryRecord
		var bytes int64
		for _, h := range history {
			if h.Class != class {
				continue
			}
			members = append(members, h)
			bytes += h.Size
			if !h.Pinned && !InRunWindow(h.UpdatedAt, now) {
				deletable = append(deletable, h)
			}
		}
		sort.SliceStable(deletable, func(i, j int) bool {
			a, b := deletable[i], deletable[j]
			af, bf := a.UpdatedAt.After(now), b.UpdatedAt.After(now)
			if af != bf {
				return af
			}
			if !a.StartedAt.Equal(b.StartedAt) {
				return a.StartedAt.Before(b.StartedAt)
			}
			return a.ID < b.ID
		})
		count := len(members)
		for count > maxRecords || bytes > maxBytes {
			if len(deletable) == 0 {
				return nil, fmt.Errorf("%w: class %s holds %d records and %d bytes (at most %d and %d) and the rest are from the last 60 minutes or the previous run", ErrHistoryFull, class, count, bytes, maxRecords, maxBytes)
			}
			victims = append(victims, deletable[0])
			count--
			bytes -= deletable[0].Size
			deletable = deletable[1:]
		}
	}
	return victims, nil
}

// ErrRunLimit is returned when as many runs as the host's limit allows have
// started in the last 60 minutes.
var ErrRunLimit = errors.New("maintenance run limit reached")
