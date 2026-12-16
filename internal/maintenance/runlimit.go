package maintenance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"time"
	"unicode/utf8"
)

// The run limit is the number of maintenance runs a host admits in any 60
// minutes, whatever their mode (PATCH-DASH-001 AD-006, FR-059, FR-066). It is a
// setting of the host: a root-owned file that neither a request, the agent's
// configuration nor the server can carry. Root reads it at every start; the
// agent and `riot-agent doctor` read it only to answer in words.
//
// The number appears as a literal only here, in the installer's default file and
// in tests and docs. Never add a field to the file: an older helper takes an
// unknown field as a fault and falls back to RunLimitFaultValue. A further
// setting belongs in a file of its own beside it.
const (
	// RunLimitDir is the root-owned directory of the host's maintenance settings.
	RunLimitDir = "/etc/riot-maintenance"
	// RunLimitPath is the setting file.
	RunLimitPath = RunLimitDir + "/run-limit.json"
	// RunLimitMaxBytes bounds the setting file.
	RunLimitMaxBytes = 512
	// RunLimitVersion is the only accepted version of the file.
	RunLimitVersion = 1

	// RunLimitDefault applies when there is no file or no directory.
	RunLimitDefault = 12
	// RunLimitMin and RunLimitMax are the allowed values. The upper end is 24
	// because one run takes up to 35 minutes, so more runs help nobody, and
	// because the history can protect at most 27 recent records in one
	// directory without losing the way back to an older helper.
	RunLimitMin = 6
	RunLimitMax = 24
	// RunLimitFaultValue applies for every fault. It is the lowest allowed value,
	// so it is never above what the owner meant, and 6 runs an hour stay possible.
	RunLimitFaultValue = RunLimitMin

	// RunWindow is the period in which runs are counted, and in which records are
	// never deleted.
	RunWindow = 60 * time.Minute
)

// RunLimitOrigin says where the value in force comes from.
type RunLimitOrigin string

const (
	// RunLimitFromFile: a valid file.
	RunLimitFromFile RunLimitOrigin = "file"
	// RunLimitFromDefault: no file, or no directory. Only root can remove the file.
	RunLimitFromDefault RunLimitOrigin = "default"
	// RunLimitFromFault: anything else. Value is RunLimitFaultValue and Fault says why.
	RunLimitFromFault RunLimitOrigin = "fault"
	// RunLimitUnreadable: the caller is not root and the file or a directory above
	// it is closed to its account. Value is 0: the caller cannot know the limit,
	// and root decides.
	RunLimitUnreadable RunLimitOrigin = "unreadable"
)

// RunLimit is the answer of the reader: the value in force, where it comes from
// and, for a fault, the reason.
type RunLimit struct {
	Value  int
	Origin RunLimitOrigin
	Fault  error
}

// DefaultRunLimitBytes returns the exact bytes the installer writes for a host
// without a setting. A test compares the installer's literal with it.
func DefaultRunLimitBytes() []byte {
	return []byte(fmt.Sprintf(`{"version":%d,"max_runs_per_hour":%d}`+"\n", RunLimitVersion, RunLimitDefault))
}

// ParseRunLimit strictly parses the setting file: at most RunLimitMaxBytes,
// valid UTF-8, one JSON object with exactly the keys version (1) and
// max_runs_per_hour, each once, no null, no trailing data but white space.
// max_runs_per_hour is a whole number written in plain digits within
// RunLimitMin to RunLimitMax. A value out of range is a fault and is never cut
// down, so that a mistake is noticed.
func ParseRunLimit(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, errors.New("the file is empty")
	}
	if len(data) > RunLimitMaxBytes {
		return 0, fmt.Errorf("the file is larger than %d bytes", RunLimitMaxBytes)
	}
	if !utf8.Valid(data) {
		return 0, errors.New("the file is not valid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return 0, errors.New("the file must be one JSON object")
	}
	seen := map[string]bool{}
	limit := 0
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return 0, fmt.Errorf("the file is not valid JSON: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return 0, errors.New("the file is not valid JSON")
		}
		if seen[key] {
			return 0, fmt.Errorf("the field %q is repeated", key)
		}
		seen[key] = true
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return 0, fmt.Errorf("the file is not valid JSON: %w", err)
		}
		switch key {
		case "version":
			if string(raw) != strconv.Itoa(RunLimitVersion) {
				return 0, fmt.Errorf("unsupported version %s", abbreviate(raw))
			}
		case "max_runs_per_hour":
			if limit, err = parseLimitNumber(raw); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("unknown field %q", abbreviate([]byte(key)))
		}
	}
	if _, err := d.Token(); err != nil {
		return 0, fmt.Errorf("the file is not valid JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return 0, errors.New("the file has data after the object")
	}
	if !seen["version"] || !seen["max_runs_per_hour"] {
		return 0, errors.New("the file must have exactly the fields version and max_runs_per_hour")
	}
	return limit, nil
}

// parseLimitNumber accepts only a whole number in plain digits that lies in the
// allowed range. 12.0, 1e1, "12", null, a sign or a leading zero are faults.
func parseLimitNumber(raw []byte) (int, error) {
	if len(raw) == 0 {
		return 0, errors.New("max_runs_per_hour is empty")
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("max_runs_per_hour %s is not a whole number in plain digits", abbreviate(raw))
		}
	}
	outside := fmt.Errorf("max_runs_per_hour %s is outside %d to %d", abbreviate(raw), RunLimitMin, RunLimitMax)
	if len(raw) > 3 {
		return 0, outside
	}
	n, err := strconv.Atoi(string(raw))
	if err != nil || n < RunLimitMin || n > RunLimitMax {
		return 0, outside
	}
	return n, nil
}

// abbreviate shortens text that comes from the file before it reaches a log line.
func abbreviate(b []byte) string {
	s := bytes.ToValidUTF8(b, []byte("?"))
	if len(s) > 24 {
		s = append(append([]byte(nil), s[:24]...), "..."...)
	}
	q, _ := json.Marshal(string(s))
	return string(q)
}

// ResolveRunLimit applies the table "what root finds" of AD-006 to the result of
// reading the setting file. data is the file's content when readErr is nil.
// privileged is true for root. A missing file or directory gives the default;
// every other fault gives RunLimitFaultValue. Only an unprivileged caller that is
// refused by permissions gets RunLimitUnreadable, because it cannot tell more.
// Root that is refused treats it as a fault, so that it can never run with a
// higher value than the owner set.
func ResolveRunLimit(data []byte, readErr error, privileged bool) RunLimit {
	if readErr == nil {
		value, err := ParseRunLimit(data)
		if err == nil {
			return RunLimit{Value: value, Origin: RunLimitFromFile}
		}
		return RunLimit{Value: RunLimitFaultValue, Origin: RunLimitFromFault, Fault: err}
	}
	if errors.Is(readErr, fs.ErrNotExist) {
		return RunLimit{Value: RunLimitDefault, Origin: RunLimitFromDefault}
	}
	if !privileged && errors.Is(readErr, fs.ErrPermission) {
		return RunLimit{Origin: RunLimitUnreadable, Fault: readErr}
	}
	return RunLimit{Value: RunLimitFaultValue, Origin: RunLimitFromFault, Fault: readErr}
}

// FaultLogLine is the one journal line of a start with a faulty setting: the
// path, the reason, and that the lowest value applies.
func (l RunLimit) FaultLogLine() string {
	return fmt.Sprintf("run limit setting %s is faulty: %v; %d runs per hour apply", RunLimitPath, l.Fault, l.Value)
}
