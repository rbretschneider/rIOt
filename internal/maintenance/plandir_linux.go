//go:build linux

package maintenance

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// PlanDirState is what InspectPlanDirectory found.
type PlanDirState int

const (
	// PlanDirUsable: owner, group, mode and every entry are as the helper wants them.
	PlanDirUsable PlanDirState = iota
	// PlanDirMissing: the directory does not exist (a helper update without the installer).
	PlanDirMissing
	// PlanDirUnsafe: a wrong owner, group or mode, a link, too many names, or an entry
	// the helper would refuse. Detail names the fault and the file.
	PlanDirUnsafe
	// PlanDirUnreadable: this account cannot look at the directory or at one file in it; root decides.
	PlanDirUnreadable
	// PlanDirInUse: a file kept changing between two looks.
	PlanDirInUse
)

// PlanDirReport is the answer of InspectPlanDirectory.
type PlanDirReport struct {
	State   PlanDirState
	Records int    // entries checked when State is PlanDirUsable
	Detail  string // the exact fault, with the file name, for Unsafe and Unreadable
}

// InspectPlanDirectory checks the records directory of the new actions with the
// helper's own tests and writes nothing (PATCH-DASH-001 S6-06). The path has no
// link and only safe parents; the directory is owned by root, has the group of
// the agent account and the mode 0750 exactly; it has at most 256 names that are
// not temporary names; each one is running.json (unfinished) or <uuid>.json
// (finished, same ID); each a regular root-owned file with one link, at most
// 0640 and 1 MiB, and a valid record. It reads one file at a time and stops at
// the first fault. A file that disappears during the read starts one second
// pass; if that happens again the answer is PlanDirInUse.
func InspectPlanDirectory() PlanDirReport { return InspectPlanDirectoryAt(PlanStateDir) }

func inspectPlanDirAt(path string, gid int) PlanDirReport {
	rep := inspectPlanDirOnce(path, gid)
	if rep.State == PlanDirInUse {
		rep = inspectPlanDirOnce(path, gid)
	}
	return rep
}

func inspectPlanDirOnce(path string, gid int) PlanDirReport {
	dir, err := openStateDir(path, gid)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return PlanDirReport{State: PlanDirMissing}
		case errors.Is(err, os.ErrPermission):
			return PlanDirReport{State: PlanDirUnreadable, Detail: err.Error()}
		}
		return PlanDirReport{State: PlanDirUnsafe, Detail: err.Error()}
	}
	defer dir.Close()
	names, _, err := listDirNames(dir)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return PlanDirReport{State: PlanDirUnreadable, Detail: err.Error()}
		}
		return PlanDirReport{State: PlanDirUnsafe, Detail: err.Error()}
	}
	for _, name := range names {
		if planDirBeforeRead != nil {
			planDirBeforeRead(name)
		}
		data, rerr := readSafeAt(dir, name, MaxPlanRecordBytes, 0, 0640)
		if rerr != nil {
			if errors.Is(rerr, os.ErrPermission) || errors.Is(rerr, unix.EACCES) || errors.Is(rerr, unix.EPERM) {
				// This account may not read the file: root decides (S6-12). Not a fault of the file.
				return PlanDirReport{State: PlanDirUnreadable, Detail: planEntryFault(name, rerr)}
			}
			if errors.Is(rerr, os.ErrNotExist) || errors.Is(rerr, unix.ENOENT) || errors.Is(rerr, errReplacedWhileRead) {
				return PlanDirReport{State: PlanDirInUse}
			}
			return PlanDirReport{State: PlanDirUnsafe, Detail: planEntryFault(name, rerr)}
		}
		rec, perr := parsePlanRecord(data)
		if perr != nil {
			return PlanDirReport{State: PlanDirUnsafe, Detail: planEntryFault(name, perr)}
		}
		if cerr := checkPlanEntry(name, rec); cerr != nil {
			return PlanDirReport{State: PlanDirUnsafe, Detail: planEntryFault(name, cerr)}
		}
	}
	return PlanDirReport{State: PlanDirUsable, Records: len(names)}
}

// checkPlanEntry is the naming and state rule of the helper's own reader: running.json
// holds an unfinished record, every other name is <command ID>.json with a finished
// record of that ID.
func checkPlanEntry(name string, rec PlanRecord) error {
	if name == PlanRunningName {
		if rec.Terminal() {
			return errors.New("running record is finished")
		}
		return nil
	}
	id := strings.TrimSuffix(name, ".json")
	if len(name) < 6 || name != id+".json" || !ValidCommandID(id) || rec.CommandID != id || !rec.Terminal() {
		return errors.New("unrecognized or unfinished entry requires operator review")
	}
	return nil
}

func planEntryFault(name string, cause error) string {
	return fmt.Sprintf("plan history entry %s is not usable: %v", abbreviate([]byte(name)), cause)
}

// InspectPlanDirectoryAt is InspectPlanDirectory over an explicit path, for tests.
func InspectPlanDirectoryAt(path string) PlanDirReport {
	_, gid, err := agentIdentity()
	if err != nil {
		return PlanDirReport{State: PlanDirUnreadable, Detail: err.Error()}
	}
	return inspectPlanDirAt(path, gid)
}

// planDirBeforeRead is a test seam: it runs before each entry is read, so a test can make a
// file disappear at exactly that moment. Production code leaves it nil.
var planDirBeforeRead func(name string)
