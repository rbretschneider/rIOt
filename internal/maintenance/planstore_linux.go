//go:build linux

package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// The records of the new actions (PATCH-DASH-001 AD-006). The directory is root:riot
// 0750 and lies beside StateDir. Nothing in it, damaged or missing, may stop
// full, security or repair: those modes meet it only through PlanRunStarts,
// which never returns an error. The new actions refuse on any fault here.

// PlanStore is the directory of the records of the new actions.
type PlanStore struct {
	dir     *os.File
	path    string
	gid     int
	journal func(string) error
	// otherHas reports whether the existing directory already has a record of the
	// command (the duplicate rule of AD-006). An error refuses the run.
	otherHas func(id string) (bool, error)
}

// OpenPlanStore opens PlanStateDir. A missing directory, wrong rights or a link
// are errors: the new action then refuses (R3 text with the install.sh hint).
func OpenPlanStore() (*PlanStore, error) {
	_, gid, err := agentIdentity()
	if err != nil {
		return nil, err
	}
	return OpenPlanStoreAt(PlanStateDir, gid, existingDirHas(StateDir))
}

// OpenPlanStoreAt is the test seam of OpenPlanStore, beside OpenStoreAt.
func OpenPlanStoreAt(path string, gid int, otherHas func(id string) (bool, error)) (*PlanStore, error) {
	dir, err := openStateDir(path, gid)
	if err != nil {
		return nil, err
	}
	return &PlanStore{dir: dir, path: path, gid: gid, journal: journalToStderr, otherHas: otherHas}, nil
}

// existingDirHas answers whether the existing history directory has an archive of
// the command, or holds it as its current record.
func existingDirHas(dir string) func(string) (bool, error) {
	return func(id string) (bool, error) {
		if _, err := ReadRecord(filepath.Join(dir, id+".json")); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		cur, err := ReadRecord(filepath.Join(dir, "current.json"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return cur.CommandID == id, nil
	}
}

// Close closes the directory descriptor.
func (s *PlanStore) Close() error { return s.dir.Close() }

func (s *PlanStore) log(line string) {
	if s.journal != nil {
		_ = s.journal(line)
	}
}

type planFile struct {
	name string
	rec  PlanRecord
	size int64
}

// readHistory lists the directory under the maintenance lock with the bounded
// listing every reader shares. Every entry must be running.json, a temporary
// file of atomicWrite or a finished record named after its command ID. Anything
// else, and any record that does not parse, is a fault: the new actions refuse,
// and the journal names the file.
func (s *PlanStore) readHistory() (files []planFile, running *planFile, temps []string, err error) {
	names, temps, err := listDirNames(s.dir)
	if err != nil {
		s.log("plan history refused: " + err.Error())
		return nil, nil, nil, err
	}
	for _, name := range names {
		data, rerr := readSafeAt(s.dir, name, MaxPlanRecordBytes, 0, 0640)
		if rerr != nil {
			return nil, nil, nil, s.fault(name, rerr)
		}
		rec, perr := parsePlanRecord(data)
		if perr != nil {
			return nil, nil, nil, s.fault(name, perr)
		}
		pf := planFile{name: name, rec: rec, size: int64(len(data))}
		if name == PlanRunningName {
			if rec.Terminal() {
				return nil, nil, nil, s.fault(name, errors.New("running record is finished"))
			}
			running = &pf
			continue
		}
		if id := name[:len(name)-len(".json")]; len(name) < 6 || name != id+".json" || !ValidCommandID(id) || rec.CommandID != id || !rec.Terminal() {
			return nil, nil, nil, s.fault(name, errors.New("unrecognized or unfinished entry requires operator review"))
		}
		files = append(files, pf)
	}
	return files, running, temps, nil
}

func (s *PlanStore) fault(name string, cause error) error {
	line := fmt.Sprintf("plan history entry %s is not usable: %v", abbreviate([]byte(name)), cause)
	s.log(line)
	return errors.New(line)
}

// CheckStarts returns the start times of the Check now runs that were not
// refused, the unfinished one included: its refresh may have run. The 10-minute
// rule of root counts these (AD-007).
func (s *PlanStore) CheckStarts() ([]time.Time, error) {
	files, running, _, err := s.readHistory()
	if err != nil {
		return nil, err
	}
	var starts []time.Time
	for _, f := range files {
		if f.rec.Mode == PlanModeCheck && f.rec.Result != PlanResultRefused {
			starts = append(starts, f.rec.StartedAt)
		}
	}
	if running != nil && running.rec.Mode == PlanModeCheck {
		starts = append(starts, running.rec.StartedAt)
	}
	return starts, nil
}

// Begin starts a run: duplicate checks in both directories, the unfinished record
// of an earlier run settled, rotation, then running.json. A record of a run that
// ended and was archived but whose running.json is left is removed; one that has
// no archive is archived as interrupted. Nothing has to be undone for either:
// these runs release no holds and change no configuration.
func (s *PlanStore) Begin(rec PlanRecord) error {
	if err := rec.Validate(); err != nil {
		return err
	}
	files, running, temps, err := s.readHistory()
	if err != nil {
		return err
	}
	if running != nil && running.rec.CommandID == rec.CommandID {
		return errors.New("maintenance command already recorded")
	}
	for _, f := range files {
		if f.rec.CommandID == rec.CommandID {
			return errors.New("maintenance command already completed")
		}
	}
	if s.otherHas != nil {
		has, err := s.otherHas(rec.CommandID)
		if err != nil {
			return fmt.Errorf("cannot check the existing history for this command: %w", err)
		}
		if has {
			return errors.New("maintenance command already recorded in the existing history")
		}
	}
	if running != nil {
		archived := false
		for _, f := range files {
			if f.rec.CommandID == running.rec.CommandID {
				archived = true
			}
		}
		if !archived {
			closed := interruptedPlanRecord(running.rec, rec.StartedAt)
			data, err := marshalPlan(closed)
			if err != nil {
				return err
			}
			if err = atomicWrite(s.dir, closed.CommandID+".json", data, 0640, 0, s.gid, true); err != nil {
				return fmt.Errorf("archive interrupted plan record: %w", err)
			}
			files = append(files, planFile{name: closed.CommandID + ".json", rec: closed, size: int64(len(data))})
		}
		if err := unix.Unlinkat(int(s.dir.Fd()), PlanRunningName, 0); err != nil {
			return fmt.Errorf("remove running record: %w", err)
		}
	}
	history := make([]HistoryRecord, 0, len(files))
	for _, f := range files {
		history = append(history, HistoryRecord{ID: f.rec.CommandID, Mode: f.rec.Mode, Outcome: f.rec.Outcome,
			StartedAt: f.rec.StartedAt, UpdatedAt: f.rec.UpdatedAt, Size: f.size, Class: ClassifyPlanRecord(f.rec)})
	}
	victims, err := PlanRotation(history, PlanHistoryLimits(), rec.StartedAt, rec.Quiet())
	if err != nil {
		s.log("plan history refused: " + err.Error())
		return err
	}
	sweepTempFiles(s.dir, s.journal, temps, rec.StartedAt)
	for _, v := range victims {
		if err := s.removeRecord(v); err != nil {
			return err
		}
	}
	if len(victims) > 0 || running != nil {
		if err := s.dir.Sync(); err != nil {
			return err
		}
	}
	return s.Save(rec)
}

// interruptedPlanRecord closes a record that a dead helper left behind. Its end
// is the later of the clock and its own start, so Validate accepts it also when
// the clock stands before the start (S1-06, AD-006 "Closing a record").
func interruptedPlanRecord(rec PlanRecord, now time.Time) PlanRecord {
	end := laterOfClock(now.UTC(), rec.StartedAt)
	rec.Outcome, rec.Phase, rec.Result, rec.Refusal = "interrupted", planPhaseFinished, "", ""
	rec.ExitCode = 1
	rec.UpdatedAt, rec.FinishedAt = end, &end
	rec.Summary = "Previous run stopped without a verified result"
	return rec
}

func marshalPlan(rec PlanRecord) ([]byte, error) {
	data, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	if len(data) > rec.RecordLimit() {
		return nil, errors.New("plan record too large")
	}
	return data, nil
}

// Save writes running.json.
func (s *PlanStore) Save(rec PlanRecord) error {
	if err := rec.Validate(); err != nil {
		return err
	}
	data, err := marshalPlan(rec)
	if err != nil {
		return err
	}
	return atomicWrite(s.dir, PlanRunningName, data, 0640, 0, s.gid, false)
}

// Finish writes the archive <id>.json (exclusive, synced) and then removes
// running.json. A crash between the two leaves both, and the next start removes
// running.json.
func (s *PlanStore) Finish(rec PlanRecord) error {
	if !rec.Terminal() {
		return errors.New("cannot finish a nonterminal plan record")
	}
	if err := rec.Validate(); err != nil {
		return err
	}
	data, err := marshalPlan(rec)
	if err != nil {
		return err
	}
	if err = atomicWrite(s.dir, rec.CommandID+".json", data, 0640, 0, s.gid, true); err != nil {
		return fmt.Errorf("archive plan record: %w", err)
	}
	if err = unix.Unlinkat(int(s.dir.Fd()), PlanRunningName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("remove running record: %w", err)
	}
	return s.dir.Sync()
}

// removeRecord deletes one finished record after one journal line with its hash,
// as the existing directory does. If the line cannot be written the record stays.
func (s *PlanStore) removeRecord(v HistoryRecord) error {
	name := v.ID + ".json"
	data, err := readSafeAt(s.dir, name, MaxPlanRecordBytes, 0, 0640)
	if err != nil {
		return fmt.Errorf("plan record %s cannot be re-read: %w", v.ID, err)
	}
	rec, err := parsePlanRecord(data)
	if err != nil || !rec.Terminal() || rec.CommandID != v.ID {
		return fmt.Errorf("plan record %s changed before it was removed", v.ID)
	}
	sum := sha256.Sum256(data)
	line := fmt.Sprintf("history removed id=%s mode=%s outcome=%s started=%s sha256=%s",
		rec.CommandID, rec.Mode, rec.Outcome, rec.StartedAt.UTC().Format(time.RFC3339), hex.EncodeToString(sum[:]))
	if s.journal == nil {
		return errors.New("plan record kept: no journal to write its removal to")
	}
	if err := s.journal(line); err != nil {
		return fmt.Errorf("plan record %s kept: its removal could not be logged: %w", v.ID, err)
	}
	if err := unix.Unlinkat(int(s.dir.Fd()), name, 0); err != nil {
		return fmt.Errorf("remove plan record %s: %w", v.ID, err)
	}
	return nil
}

// PlanRunStarts is the only way the existing modes meet this directory: it
// returns the times that may count as runs towards the run limit. It never
// returns an error and never writes. A directory that is missing, has wrong
// rights or cannot be listed adds nothing. An entry that cannot be read or
// parsed stands for one run at its file time, and the limit then counts it only
// if that time is recent. At most maxHistoryEntries names are looked at.
func PlanRunStarts() []time.Time { return planRunStartsAt(PlanStateDir) }

func planRunStartsAt(path string) []time.Time {
	dir, _, err := openParent(filepath.Join(path, PlanRunningName), -1)
	if err != nil {
		return nil
	}
	defer dir.Close()
	var st unix.Stat_t
	if err = unix.Fstat(int(dir.Fd()), &st); err != nil || st.Uid != 0 {
		return nil
	}
	names, _, err := listDirNames(dir)
	if err != nil {
		return nil
	}
	var starts []time.Time
	seen := map[string]bool{}
	for _, name := range names {
		if data, rerr := readSafeAt(dir, name, MaxPlanRecordBytes, 0, 0640); rerr == nil {
			if rec, perr := parsePlanRecord(data); perr == nil {
				if !seen[rec.CommandID] {
					seen[rec.CommandID] = true
					starts = append(starts, rec.StartedAt)
				}
				continue
			}
		}
		var fst unix.Stat_t
		if unix.Fstatat(int(dir.Fd()), name, &fst, unix.AT_SYMLINK_NOFOLLOW) == nil {
			starts = append(starts, time.Unix(int64(fst.Mtim.Sec), int64(fst.Mtim.Nsec)))
		}
	}
	return starts
}

// ReadPlanRunning reads running.json for the agent. A file that cannot be parsed
// is reported as present with its file time standing for its start (AD-006). An
// error is returned only when the file's time cannot be read at all.
func ReadPlanRunning() (PlanRunning, error) { return readPlanRunningAt(PlanStateDir) }

func readPlanRunningAt(path string) (PlanRunning, error) {
	dir, _, err := openParent(filepath.Join(path, PlanRunningName), -1)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PlanRunning{}, nil
		}
		return PlanRunning{}, err
	}
	defer dir.Close()
	var fst unix.Stat_t
	if err = unix.Fstatat(int(dir.Fd()), PlanRunningName, &fst, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return PlanRunning{}, nil
		}
		return PlanRunning{}, err
	}
	out := PlanRunning{Present: true, Start: time.Unix(int64(fst.Mtim.Sec), int64(fst.Mtim.Nsec))}
	data, err := readSafeAt(dir, PlanRunningName, MaxPlanRecordBytes, 0, 0640)
	if err != nil {
		return out, nil
	}
	rec, err := parsePlanRecord(data)
	if err != nil || rec.Terminal() {
		return out, nil
	}
	out.Parsed, out.Record, out.Start = true, rec, rec.StartedAt
	return out, nil
}

// ReadPlanTerminal reads the archive of a finished new run for the agent.
func ReadPlanTerminal(id string) (PlanRecord, error) { return readPlanTerminalAt(PlanStateDir, id) }

func readPlanTerminalAt(path, id string) (PlanRecord, error) {
	if !ValidCommandID(id) {
		return PlanRecord{}, errors.New("invalid command UUID")
	}
	data, err := readSafe(filepath.Join(path, id+".json"), MaxPlanRecordBytes, 0, -1)
	if err != nil {
		return PlanRecord{}, err
	}
	rec, err := parsePlanRecord(data)
	if err != nil {
		return PlanRecord{}, err
	}
	if rec.CommandID != id || !rec.Terminal() {
		return PlanRecord{}, errors.New("terminal plan record does not match requested command and outcome")
	}
	return rec, nil
}

// RunStartsForAgent returns the start times of both directories by the rules of
// the helper's own count, for the agent's advisory test (R18 in words). The
// existing directory is read strictly, so a fault there is an error and the
// agent leaves the decision to root; the new one never errors.
func RunStartsForAgent() ([]time.Time, error) {
	_, gid, err := agentIdentity()
	if err != nil {
		return nil, err
	}
	return runStartsAt(StateDir, PlanStateDir, gid)
}

func runStartsAt(oldDir, newDir string, gid int) ([]time.Time, error) {
	s, err := openStore(oldDir, gid)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	starts, err := s.runStarts()
	if err != nil {
		return nil, err
	}
	return append(starts, planRunStartsAt(newDir)...), nil
}

// ReadAnyInbox reads the inbox like ReadInbox, but also accepts a plan request
// (version 3). ReadInbox itself is unchanged and knows versions 1 and 2 only.
func ReadAnyInbox() (Inbox, error) {
	data, err := ReadAgentFile(InboxPath, MaxRequestBytes)
	if err != nil {
		return Inbox{}, err
	}
	return ParseInbox(data)
}

// WritePlanRequest writes a plan request into the inbox, as WriteRequest does for
// versions 1 and 2.
func WritePlanRequest(req PlanRequest) error {
	if err := ValidatePlanRequest(req); err != nil {
		return err
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	dir, base, err := openParent(InboxPath, os.Geteuid())
	if err != nil {
		return err
	}
	defer dir.Close()
	return atomicWrite(dir, base, data, 0600, os.Geteuid(), os.Getegid(), false)
}
