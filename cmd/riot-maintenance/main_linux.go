//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/extraupd"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/maintenance/planrun"
)

const (
	aptListsDir    = "/var/lib/apt/lists"
	aptPeriodicDir = "/var/lib/apt/periodic"
	// aptSuccessStampName is the file apt's own post-update hook touches. The
	// agent reads it with the lists directory (collectors/listsfresh.go).
	aptSuccessStampName = "update-success-stamp"
	aptSourcesBudget    = 1000
	rootUID             = 0

	// launcherExitCode is the exit status of a launcher that refused or failed
	// before exec (EXTRA-UPD-001 section 6.1).
	launcherExitCode = 125
)

// init locks the main goroutine to the main thread. The step launcher unshares
// a mount namespace, which belongs to one thread and must be the thread that
// execs (SEC-009). Locking in init keeps every later "own table" read on it.
func init() { runtime.LockOSThread() }

// launcherExit carries the exit status of a failed launcher.
type launcherExit struct{ err *maintenance.LauncherError }

func (e launcherExit) Error() string { return e.err.Error() }

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "maintenance:", err)
		var le launcherExit
		if errors.As(err, &le) {
			os.Exit(launcherExitCode)
		}
		os.Exit(1)
	}
}

// capabilitiesText is what `--capabilities` prints: the request versions this
// helper accepts and the updaters it implements. The agent reads it to decide
// whether it may send a version 2 request (AD-002).
func capabilitiesText() string {
	var ids []string
	for _, u := range extraupd.Registry() {
		ids = append(ids, u.ID())
	}
	return "request-versions=1,2,3,4\nextra-updaters=" + strings.Join(ids, ",") + "\n"
}

func run(args []string) error { return runWith(args, os.Stdout) }

// runWith handles the argv modes in a fixed order. --capabilities comes first,
// before any environment, file, lock or privilege check, so an unprivileged
// agent can probe the installed binary (SEC-007). --run-extra is the step
// launcher. No argument is the worker. Anything else is an error.
func runWith(args []string, stdout io.Writer) error {
	if len(args) == 1 && args[0] == "--capabilities" {
		_, err := io.WriteString(stdout, capabilitiesText())
		return err
	}
	if len(args) > 0 && args[0] == maintenance.LauncherArg {
		if err := maintenance.RunExtraMain(args); err != nil {
			return launcherExit{err}
		}
		return errors.New("launcher returned without exec")
	}
	if len(args) != 0 {
		return errors.New("maintenance helper accepts no arguments")
	}
	if os.Geteuid() != 0 {
		return errors.New("maintenance helper requires root")
	}
	syscall.Umask(0027)
	lock, err := maintenance.AcquireLock()
	if err != nil {
		return err
	}
	defer lock.Close()
	store, err := maintenance.OpenStore()
	if err != nil {
		return err
	}
	defer store.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	worker := maintenance.Worker{
		Store:   store,
		Runner:  maintenance.ExecRunner{},
		Holds:   collectors.NewDetachedAptHolds(),
		Sources: aptSourcesFingerprint,
		Extras: &maintenance.ExtraEnv{
			FS:        extraupd.OSRoot(),
			Policy:    maintenance.ReadExtraPolicy,
			Lock:      maintenance.DpkgLockState,
			Busy:      maintenance.DietPiBusy,
			Unit:      maintenance.EffectiveUnit,
			Trust:     maintenance.TrustWalk,
			LastStart: store.LatestExtraStart,
			Step:      maintenance.ExtraLaunchRunner{},

			ReconcileFlags: maintenance.ReconcileDietPiFlags,
		},
	}
	wireListAge(&worker)
	return start(ctx, store, &worker, productionSeams())
}

// startStore is the part of the root state that the start order uses.
type startStore interface {
	maintenance.RecordStore
	CheckRunLimitPlus(now time.Time, limit int, other []time.Time) error
}

// startSeams are the effects of a start that tests replace.
type startSeams struct {
	readLimit     func() maintenance.RunLimit
	prerequisites func(context.Context) error
	readTerminal  func(id string) (maintenance.Record, error)
	readInbox     func() (maintenance.Inbox, error)
	// planStarts is the count-only reader of the new records directory: it never
	// fails. runPlan runs a plan request (version 3); a nil seam refuses it.
	planStarts func() []time.Time
	runPlan    func(context.Context, maintenance.PlanRequest) error
	now        func() time.Time
	journal    func(line string)
}

func productionSeams() startSeams {
	return startSeams{
		readLimit:     maintenance.ReadRunLimit,
		prerequisites: maintenance.CheckPrerequisites,
		readTerminal:  maintenance.ReadTerminal,
		readInbox:     maintenance.ReadAnyInbox,
		planStarts:    maintenance.PlanRunStarts,
		runPlan:       runPlanProduction,
		now:           time.Now,
		journal:       func(line string) { fmt.Fprintln(os.Stderr, "maintenance:", line) },
	}
}

// start is the order of a start after the lock and the store (PATCH-DASH-001
// AD-006), and it matters:
//
//  1. An unfinished run, or one with released holds, is recovered as before: the
//     prerequisites, the holds put back, the record closed, the request refused.
//     No run starts. This comes first because a reached run limit must never keep
//     kernel and GPU holds off for up to an hour, and it never reads the setting,
//     so a fault in the setting cannot reach it.
//  2. The run limit setting is read and the run limit is checked. A fault in the
//     setting goes to the journal only: the run's output and records stay as they
//     were. A refused run writes no record.
//  3. Only then the prerequisites and the request.
func start(ctx context.Context, store startStore, worker *maintenance.Worker, seams startSeams) error {
	prior, err := store.Current()
	if err == nil && (!prior.Terminal() || prior.HoldsReleased) {
		if err = seams.prerequisites(ctx); err != nil {
			return err
		}
		if archived, archiveErr := seams.readTerminal(prior.CommandID); archiveErr == nil && archived.Terminal() && !archived.HoldsReleased {
			if err = store.Save(archived); err != nil {
				return err
			}
			return errors.New("previous durable terminal result restored; fresh operator retry required")
		}
		_, recoveryErr := worker.RecoverInterrupted(ctx, prior)
		return errors.Join(errors.New("previous maintenance interrupted; holds recovery attempted; fresh operator retry required"), recoveryErr)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read previous status: %w", err)
	}
	limit := seams.readLimit()
	if limit.Fault != nil && limit.Origin == maintenance.RunLimitFromFault {
		seams.journal(limit.FaultLogLine())
	}
	value := limit.Value
	if limit.Origin == maintenance.RunLimitUnreadable {
		// Root is never "unreadable" (it treats a refusal as a fault), but a value of
		// zero must never mean "no limit" or "no run": use the fault value.
		value = maintenance.RunLimitFaultValue
	}
	var other []time.Time
	if seams.planStarts != nil {
		other = seams.planStarts()
	}
	if err = store.CheckRunLimitPlus(seams.now(), value, other); err != nil {
		return err
	}
	if err = seams.prerequisites(ctx); err != nil {
		return err
	}
	in, err := seams.readInbox()
	if err != nil {
		return err
	}
	if in.Plan != nil {
		if seams.runPlan == nil {
			return errors.New("this helper cannot run a plan request")
		}
		return seams.runPlan(ctx, *in.Plan)
	}
	if in.Request == nil {
		return errors.New("empty maintenance request")
	}
	_, err = worker.Execute(ctx, *in.Request)
	return err
}

// runPlanProduction runs a plan request with the production wiring: the new
// records directory (an error here refuses the run), and then the worker of the
// mode. Check now (version 3) has the fixed runner and the list age handling of the
// existing worker; Security only (version 4) has the worker of the planrun package,
// which is the only user of the plan library. No other mode reaches either.
func runPlanProduction(ctx context.Context, req maintenance.PlanRequest) error {
	store, err := maintenance.OpenPlanStore()
	if err != nil {
		return fmt.Errorf("the plan records directory is not usable: %w", err)
	}
	defer store.Close()
	if req.Mode == maintenance.PlanModeSecurityOnly {
		_, err = planrun.NewProduction(store, readAptListAge, restoreAptListAge, touchAptLists).Run(ctx, req)
		return err
	}
	w := maintenance.PlanWorker{Store: store, Runner: maintenance.PlanExecRunner{},
		TouchLists: touchAptLists, ListTimes: readAptListAge, RestoreListTimes: restoreAptListAge}
	_, err = w.Run(ctx, req)
	return err
}

// aptSourcesFingerprint is the production Worker.Sources: a stat-only digest of
// the apt-effective configuration files.
func aptSourcesFingerprint() (string, error) {
	entries, err := maintenance.AptSourceEntries("/", aptSourcesBudget)
	if err != nil {
		return "", err
	}
	return maintenance.AptSourcesFingerprint(entries), nil
}

// listAgeFiles names the two files whose times make up the list age the agent
// reports (internal/agent/collectors/listsfresh.go): the lists directory and
// apt's update-success-stamp. owner is the only uid that may own them.
type listAgeFiles struct {
	listsDir  string
	stampDir  string
	stampName string
	owner     uint32
}

var aptListAgeFiles = listAgeFiles{listsDir: aptListsDir, stampDir: aptPeriodicDir, stampName: aptSuccessStampName, owner: rootUID}

// wireListAge gives a worker the production list-age handling: the stamp after
// a complete refresh, and the read and restore of both times around every
// refresh (PATCH-DASH-001 AD-007).
func wireListAge(w *maintenance.Worker) {
	w.TouchLists = touchAptLists
	w.ListTimes = readAptListAge
	w.RestoreListTimes = restoreAptListAge
}

// readAptListAge is the production Worker.ListTimes.
func readAptListAge() (maintenance.ListAge, error) { return aptListAgeFiles.read() }

// restoreAptListAge is the production Worker.RestoreListTimes.
func restoreAptListAge(age maintenance.ListAge) error { return aptListAgeFiles.restore(age) }

// openOwnedDir opens path without following a link in its final component and
// verifies the opened descriptor is a directory owned by owner. The caller
// closes the descriptor.
func openOwnedDir(path string, owner uint32) (int, syscall.Stat_t, error) {
	var st syscall.Stat_t
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, st, fmt.Errorf("open %s without following symlinks: %w", path, err)
	}
	if err = syscall.Fstat(fd, &st); err != nil {
		_ = syscall.Close(fd)
		return -1, st, fmt.Errorf("stat %s: %w", path, err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR || st.Uid != owner {
		_ = syscall.Close(fd)
		return -1, st, fmt.Errorf("%s is not a directory owned by uid %d", path, owner)
	}
	return fd, st, nil
}

// openStamp opens the success stamp relative to its directory descriptor,
// without following a link, and verifies it is a regular file owned by owner.
// found is false when the directory or the file does not exist. The caller
// closes the descriptor when found.
func (f listAgeFiles) openStamp() (fd int, st syscall.Stat_t, found bool, err error) {
	dirFd, _, err := openOwnedDir(f.stampDir, f.owner)
	if errors.Is(err, syscall.ENOENT) {
		return -1, st, false, nil
	}
	if err != nil {
		return -1, st, false, err
	}
	defer syscall.Close(dirFd)
	fd, err = syscall.Openat(dirFd, f.stampName, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) {
		return -1, st, false, nil
	}
	if err != nil {
		return -1, st, false, fmt.Errorf("open %s/%s without following symlinks: %w", f.stampDir, f.stampName, err)
	}
	if err = syscall.Fstat(fd, &st); err != nil {
		_ = syscall.Close(fd)
		return -1, st, false, fmt.Errorf("stat %s/%s: %w", f.stampDir, f.stampName, err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Uid != f.owner {
		_ = syscall.Close(fd)
		return -1, st, false, fmt.Errorf("%s/%s is not a regular file owned by uid %d", f.stampDir, f.stampName, f.owner)
	}
	return fd, st, true, nil
}

// read returns both list times, each taken from a descriptor that was opened
// without following links and checked for its owner. A missing stamp is not an
// error; anything unsafe is.
func (f listAgeFiles) read() (maintenance.ListAge, error) {
	var age maintenance.ListAge
	dirFd, dirStat, err := openOwnedDir(f.listsDir, f.owner)
	if err != nil {
		return age, err
	}
	_ = syscall.Close(dirFd)
	age.Dir = time.Unix(dirStat.Mtim.Unix())
	stampFd, stampStat, found, err := f.openStamp()
	if err != nil {
		return maintenance.ListAge{}, err
	}
	if found {
		_ = syscall.Close(stampFd)
		age.Stamp, age.StampExists = time.Unix(stampStat.Mtim.Unix()), true
	}
	return age, nil
}

// restore puts both times back to age, through descriptors opened like those of
// read. The stamp is touched only if it exists now. A stamp that did not exist
// before the refresh (apt's success hook made it) gets the earlier directory
// time, so it cannot be the later of the two. Both parts are tried; the errors
// are joined.
func (f listAgeFiles) restore(age maintenance.ListAge) error {
	var errs []error
	if dirFd, _, err := openOwnedDir(f.listsDir, f.owner); err != nil {
		errs = append(errs, err)
	} else {
		errs = append(errs, setTimes(dirFd, age.Dir, f.listsDir))
		_ = syscall.Close(dirFd)
	}
	stampFd, _, found, err := f.openStamp()
	if err != nil {
		errs = append(errs, err)
	} else if found {
		target := age.Dir
		if age.StampExists {
			target = age.Stamp
		}
		errs = append(errs, setTimes(stampFd, target, f.stampDir+"/"+f.stampName))
		_ = syscall.Close(stampFd)
	}
	return errors.Join(errs...)
}

// setTimes sets the access and modification time of the open descriptor fd.
func setTimes(fd int, t time.Time, name string) error {
	tv := syscall.NsecToTimeval(t.UnixNano())
	if err := syscall.Futimes(fd, []syscall.Timeval{tv, tv}); err != nil {
		return fmt.Errorf("set times of %s: %w", name, err)
	}
	return nil
}

// touchAptLists is the production Worker.TouchLists.
func touchAptLists() error {
	return touchDirNoFollow(aptListsDir, time.Now(), rootUID)
}

// touchDirNoFollow sets path's access and modification times to now. It opens
// the final component with O_NOFOLLOW, verifies the opened descriptor is a
// directory owned by ownerUID, and then updates that same descriptor, so a
// symlink swapped in after the check cannot redirect the write (PATCH-FLOW-001
// C-5). Any doubt is an error and nothing is touched.
func touchDirNoFollow(path string, now time.Time, ownerUID uint32) error {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s without following symlinks: %w", path, err)
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if err = syscall.Fstat(fd, &st); err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return fmt.Errorf("%s is not a directory", path)
	}
	if st.Uid != ownerUID {
		return fmt.Errorf("%s is owned by uid %d, want %d", path, st.Uid, ownerUID)
	}
	stamp := syscall.NsecToTimeval(now.UnixNano())
	return syscall.Futimes(fd, []syscall.Timeval{stamp, stamp})
}
