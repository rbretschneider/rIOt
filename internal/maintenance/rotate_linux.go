//go:build linux

package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// journalToStderr is the production Store.journal. The helper's standard error
// is the system journal (StandardError=journal in the unit).
func journalToStderr(line string) error {
	_, err := fmt.Fprintln(os.Stderr, "maintenance: "+line)
	return err
}

// historyFile is one retained record of the history directory.
type historyFile struct {
	name string
	rec  Record
	size int64
}

// listNames reads the history directory in batches of historyListBatch names, so
// memory does not grow with the number of files (S1-02). It returns the names
// that are not temporary files of atomicWrite, current.json and update.json
// among them, and the temporary names. More than maxHistoryEntries names of the
// first kind are refused for operator review: only root can create them. At most
// maxTempNames temporary names are remembered; the rest is skipped in this start
// and never causes a refusal, because riot can leave such files behind
// (riot-agent-apply killed while it writes) but cannot remove them. Every reader
// of the directory uses this one function.
func (s *Store) listNames() (names, temps []string, err error) { return listDirNames(s.dir) }

// listDirNames is the one bounded listing of a history directory; both history
// directories use it.
func listDirNames(dir *os.File) (names, temps []string, err error) {
	defer func() {
		if _, seekErr := dir.Seek(0, 0); seekErr != nil && err == nil {
			names, temps, err = nil, nil, seekErr
		}
	}()
	for {
		batch, readErr := dir.ReadDir(historyListBatch)
		for _, e := range batch {
			name := e.Name()
			switch {
			case IsTempRecordName(name):
				if len(temps) < maxTempNames {
					temps = append(temps, name)
				}
			default:
				if len(names) >= maxHistoryEntries {
					return nil, nil, errors.New("root state has too many entries; operator review required")
				}
				names = append(names, name)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return names, temps, nil
		}
		if readErr != nil {
			return nil, nil, readErr
		}
	}
}

// readHistory lists the history directory under the lock. Every entry must be
// current.json, update.json, a temporary file of atomicWrite or a finished record
// named after its command ID; anything else needs operator review, as before.
// The listing is bounded (listNames). It returns the finished records and the temporary
// names.
func (s *Store) readHistory() ([]historyFile, []string, error) {
	names, temps, err := s.listNames()
	if err != nil {
		return nil, nil, err
	}
	var files []historyFile
	for _, name := range names {
		switch {
		case name == "current.json":
		case name == "update.json":
			if err := s.checkUpdateFile(name); err != nil {
				return nil, nil, err
			}
		default:
			id := strings.TrimSuffix(name, ".json")
			if !ValidCommandID(id) || name != id+".json" {
				return nil, nil, errors.New("unrecognized root state entry requires operator review")
			}
			data, err := readSafeAt(s.dir, name, MaxRecordBytes, 0, 0640)
			if err != nil {
				return nil, nil, err
			}
			rec, err := parseRecord(data)
			if err != nil || !rec.Terminal() || rec.CommandID != id {
				return nil, nil, errors.New("invalid retained maintenance record")
			}
			files = append(files, historyFile{name: name, rec: rec, size: int64(len(data))})
		}
	}
	return files, temps, nil
}

// checkUpdateFile reads update.json. riot-agent-apply replaces that file without
// the lock, so it can be renamed over between the open and the check, which
// leaves the opened file with no link. That one case gets exactly one more try;
// every other fault refuses, as before (S1-09).
func (s *Store) checkUpdateFile(name string) error {
	_, err := readSafeAtHook(s.dir, name, 8192, 0, 0640, s.afterOpenUpdate)
	if errors.Is(err, errReplacedWhileRead) {
		_, err = readSafeAtHook(s.dir, name, 8192, 0, 0640, s.afterOpenUpdate)
	}
	return err
}

// CheckRunLimit refuses a run when limit or more runs started in the last 60
// minutes. It counts every retained record, and current.json when its record is
// not among them. A record or entry that cannot be read refuses, as it does when
// a run begins. Nothing is written.
func (s *Store) CheckRunLimit(now time.Time, limit int) error {
	return s.CheckRunLimitPlus(now, limit, nil)
}

// CheckRunLimitPlus is CheckRunLimit with the start times of the other history
// directory added to the count (PlanRunStarts, which never fails).
func (s *Store) CheckRunLimitPlus(now time.Time, limit int, other []time.Time) error {
	starts, err := s.runStarts()
	if err != nil {
		return err
	}
	starts = append(starts, other...)
	if n := CountRuns(starts, now); n >= limit {
		return fmt.Errorf("%w: %d runs started in the last %d minutes, the limit is %d", ErrRunLimit, n, int(RunWindow/time.Minute), limit)
	}
	return nil
}

// runStarts is the start of every retained record, and of current.json when its
// record is not among them.
func (s *Store) runStarts() ([]time.Time, error) {
	files, _, err := s.readHistory()
	if err != nil {
		return nil, err
	}
	starts := make([]time.Time, 0, len(files)+1)
	archived := map[string]bool{}
	for _, f := range files {
		starts = append(starts, f.rec.StartedAt)
		archived[f.rec.CommandID] = true
	}
	cur, err := s.Current()
	if err == nil && !archived[cur.CommandID] {
		starts = append(starts, cur.StartedAt)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return starts, nil
}

// makeRoom rotates the history so that the run that begins now can add its
// record (AD-006). pinned is the command in current.json, whose archive is never
// deleted. If only records of the last 60 minutes could make room it returns an
// error before anything is deleted.
func (s *Store) makeRoom(now time.Time, pinned string) error {
	files, temps, err := s.readHistory()
	if err != nil {
		return err
	}
	history := make([]HistoryRecord, 0, len(files))
	for _, f := range files {
		history = append(history, HistoryRecord{
			ID: f.rec.CommandID, Mode: f.rec.Mode, Outcome: f.rec.Outcome,
			StartedAt: f.rec.StartedAt, UpdatedAt: f.rec.UpdatedAt, Size: f.size,
			Class: ClassifyRecord(f.rec), Pinned: f.rec.CommandID == pinned,
		})
	}
	victims, err := PlanRotation(history, ExistingHistoryLimits(), now, false)
	if err != nil {
		return err
	}
	s.sweepTemps(temps, now)
	for _, v := range victims {
		if err := s.removeRecord(v); err != nil {
			return err
		}
	}
	if len(victims) > 0 {
		return s.dir.Sync()
	}
	return nil
}

// removeRecord deletes one finished record. It first re-reads the record through
// the pinned directory descriptor, checks it is a regular root-owned file with
// one link and a finished record of the planned command, and writes one journal
// line with the hash of the file. If the line cannot be written, the record
// stays. Then it unlinks the same name on the same descriptor.
func (s *Store) removeRecord(v HistoryRecord) error {
	name := v.ID + ".json"
	data, err := readSafeAt(s.dir, name, MaxRecordBytes, 0, 0640)
	if err != nil {
		return fmt.Errorf("history record %s cannot be re-read: %w", v.ID, err)
	}
	rec, err := parseRecord(data)
	if err != nil || !rec.Terminal() || rec.CommandID != v.ID {
		return fmt.Errorf("history record %s changed before it was removed", v.ID)
	}
	sum := sha256.Sum256(data)
	line := fmt.Sprintf("history removed id=%s mode=%s outcome=%s started=%s sha256=%s",
		rec.CommandID, rec.Mode, rec.Outcome, rec.StartedAt.UTC().Format(time.RFC3339), hex.EncodeToString(sum[:]))
	if s.journal == nil {
		return errors.New("history record kept: no journal to write its removal to")
	}
	if err := s.journal(line); err != nil {
		return fmt.Errorf("history record %s kept: its removal could not be logged: %w", v.ID, err)
	}
	if err := unix.Unlinkat(int(s.dir.Fd()), name, 0); err != nil {
		return fmt.Errorf("remove history record %s: %w", v.ID, err)
	}
	return nil
}

// sweepTemps deletes the temporary files of atomicWrite that are regular,
// root-owned, have one link and whose time lies more than an hour from now. A
// younger one may belong to riot-agent-apply, which writes update.json without
// the lock. A failure is a journal line, never a reason to stop: the sweep must
// not get in the way of a run. At most maxTempNames names are looked at.
func (s *Store) sweepTemps(names []string, now time.Time) {
	sweepTempFiles(s.dir, s.journal, names, now)
}

// sweepTempFiles is the sweep of either history directory.
func sweepTempFiles(dir *os.File, journal func(string) error, names []string, now time.Time) {
	for _, name := range names {
		var st unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			logSweepFailure(journal, name, err)
			continue
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Nlink != 1 {
			continue
		}
		if !StaleTempFile(time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)), now) {
			continue
		}
		if err := unix.Unlinkat(int(dir.Fd()), name, 0); err != nil {
			logSweepFailure(journal, name, err)
		}
	}
}

func logSweepFailure(journal func(string) error, name string, err error) {
	if journal != nil {
		_ = journal(fmt.Sprintf("temporary file %s was not removed: %v", name, err))
	}
}
