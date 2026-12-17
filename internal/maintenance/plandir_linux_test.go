//go:build linux

package maintenance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Covers AC-053, AC-078 and ADD S6-06: the read-only check of the records directory finds every
// fault the helper itself would refuse, names the file, and writes nothing. Needs root, like the
// other store tests.

func writeEntry(t *testing.T, dir, name string, rec PlanRecord, mode os.FileMode) string {
	t.Helper()
	data, err := marshalPlan(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err = os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func finishedEntry(t *testing.T, dir string) PlanRecord {
	t.Helper()
	rec := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
	writeEntry(t, dir, rec.CommandID+".json", rec, 0640)
	return rec
}

func snapshotNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		info, _ := e.Info()
		b.WriteString(e.Name() + ":" + info.Mode().String() + ";")
	}
	return b.String()
}

func TestInspectPlanDirectory_PD_AC053_UsableDirectoryIsReportedWithItsRecordCount(t *testing.T) {
	_, dir := planDirs(t)
	finishedEntry(t, dir)
	finishedEntry(t, dir)
	running := newCheckRecord(planClock)
	writeEntry(t, dir, PlanRunningName, running, 0640)
	// A temporary name is no entry.
	if err := os.WriteFile(filepath.Join(dir, ".record-"+strings.Repeat("a", 32)), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	before := snapshotNames(t, dir)
	rep := inspectPlanDirAt(dir, os.Getegid())
	if rep.State != PlanDirUsable || rep.Records != 3 {
		t.Fatalf("[AC-053] want usable with 3 records, got %+v", rep)
	}
	if after := snapshotNames(t, dir); after != before {
		t.Errorf("[AC-053] the check wrote to the directory: %s -> %s", before, after)
	}
}

func TestInspectPlanDirectory_PD_AC053_MissingDirectory(t *testing.T) {
	_, dir := planDirs(t)
	rep := inspectPlanDirAt(filepath.Join(dir, "gone"), os.Getegid())
	if rep.State != PlanDirMissing {
		t.Fatalf("[AC-053] want missing, got %+v", rep)
	}
}

func TestInspectPlanDirectory_PD_AC053_EveryFaultOfTheDirectoryItself(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, dir string) string
	}{
		{"mode 0777 (a directory anyone can write)", func(t *testing.T, dir string) string {
			if err := os.Chmod(dir, 0777); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"mode 0770", func(t *testing.T, dir string) string {
			if err := os.Chmod(dir, 0770); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"mode 0755 (not exactly 0750)", func(t *testing.T, dir string) string {
			if err := os.Chmod(dir, 0755); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"owner is not root", func(t *testing.T, dir string) string {
			if err := os.Chown(dir, 1, os.Getegid()); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"group is not the agent's", func(t *testing.T, dir string) string {
			if err := os.Chown(dir, 0, os.Getegid()+7); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
		{"the path is a link", func(t *testing.T, dir string) string {
			link := dir + "-link"
			if err := os.Symlink(dir, link); err != nil {
				t.Fatal(err)
			}
			return link
		}},
	} {
		t.Run("[AC-053] "+tc.name, func(t *testing.T) {
			_, dir := planDirs(t)
			path := tc.setup(t, dir)
			rep := inspectPlanDirAt(path, os.Getegid())
			if rep.State != PlanDirUnsafe || rep.Detail == "" {
				t.Fatalf("[AC-053] want unsafe with a reason, got %+v", rep)
			}
		})
	}
}

func TestInspectPlanDirectory_PD_AC078_EveryFaultOfAnEntryNamesTheFile(t *testing.T) {
	big := strings.Repeat("x", MaxPlanRecordBytes+1)
	for _, tc := range []struct {
		name  string
		file  string
		setup func(t *testing.T, dir string)
	}{
		{"a damaged record", "damaged.json", func(t *testing.T, dir string) {
			os.WriteFile(filepath.Join(dir, "damaged.json"), []byte("{broken"), 0640)
		}},
		{"a finished running.json", PlanRunningName, func(t *testing.T, dir string) {
			writeEntry(t, dir, PlanRunningName, finishedCheck(newCheckRecord(planClock), PlanResultRefreshed), 0640)
		}},
		{"an unfinished record under an ID name", "", func(t *testing.T, dir string) {
			r := newCheckRecord(planClock)
			writeEntry(t, dir, r.CommandID+".json", r, 0640)
		}},
		{"a record under the name of another ID", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			writeEntry(t, dir, uuid.NewString()+".json", r, 0640)
		}},
		{"a stranger", "stranger.txt", func(t *testing.T, dir string) {
			os.WriteFile(filepath.Join(dir, "stranger.txt"), []byte("x"), 0640)
		}},
		{"a file with mode 0644", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			writeEntry(t, dir, r.CommandID+".json", r, 0644)
		}},
		{"a file with mode 0666", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			writeEntry(t, dir, r.CommandID+".json", r, 0666)
		}},
		{"a file of another owner", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			p := writeEntry(t, dir, r.CommandID+".json", r, 0640)
			os.Chown(p, 1, os.Getegid())
		}},
		{"a file with a second link", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			p := writeEntry(t, dir, r.CommandID+".json", r, 0640)
			os.Link(p, filepath.Join(dir, "extra-link"))
		}},
		{"a link instead of a file", "", func(t *testing.T, dir string) {
			r := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			os.Symlink("/etc/passwd", filepath.Join(dir, r.CommandID+".json"))
		}},
		{"a file above 1 MiB", "", func(t *testing.T, dir string) {
			os.WriteFile(filepath.Join(dir, uuid.NewString()+".json"), []byte(big), 0640)
		}},
		{"a directory in place of a file", "subdir", func(t *testing.T, dir string) {
			os.Mkdir(filepath.Join(dir, "subdir"), 0750)
		}},
		{"a valid record named a", "a", func(t *testing.T, dir string) {
			writeEntry(t, dir, "a", finishedCheck(newCheckRecord(planClock), PlanResultRefreshed), 0640)
		}},
		{"a valid record named abcd", "abcd", func(t *testing.T, dir string) {
			writeEntry(t, dir, "abcd", finishedCheck(newCheckRecord(planClock), PlanResultRefreshed), 0640)
		}},
		{"a valid record named .json", ".json", func(t *testing.T, dir string) {
			writeEntry(t, dir, ".json", finishedCheck(newCheckRecord(planClock), PlanResultRefreshed), 0640)
		}},
	} {
		t.Run("[AC-078] "+tc.name, func(t *testing.T) {
			_, dir := planDirs(t)
			tc.setup(t, dir)
			rep := inspectPlanDirAt(dir, os.Getegid())
			if rep.State != PlanDirUnsafe {
				t.Fatalf("[AC-078] want unsafe, got %+v", rep)
			}
			if !strings.Contains(rep.Detail, "plan history entry") {
				t.Errorf("[AC-078] the reason must name an entry, got %q", rep.Detail)
			}
			if tc.file != "" && !strings.Contains(rep.Detail, tc.file) {
				t.Errorf("[AC-078] the reason must name %q, got %q", tc.file, rep.Detail)
			}
		})
	}
}

func TestInspectPlanDirectory_PD_AC078_MoreThanTwoHundredFiftySixNamesIsUnsafe(t *testing.T) {
	_, dir := planDirs(t)
	for i := 0; i < maxHistoryEntries+1; i++ {
		if err := os.WriteFile(filepath.Join(dir, "n"+strings.Repeat("0", 5)+string(rune('a'+i%26))+strings.Repeat("b", i/26)), []byte("x"), 0640); err != nil {
			t.Fatal(err)
		}
	}
	rep := inspectPlanDirAt(dir, os.Getegid())
	if rep.State != PlanDirUnsafe {
		t.Fatalf("[AC-078] want unsafe, got %+v", rep)
	}
}

// The helper and the check read the same rule: whatever the store refuses, the check refuses.
func TestInspectPlanDirectory_PD_AC078_TheCheckAgreesWithTheStore(t *testing.T) {
	oldDir, dir := planDirs(t)
	os.WriteFile(filepath.Join(dir, "stranger.txt"), []byte("x"), 0640)
	s := openPlan(t, oldDir, dir)
	if err := s.Begin(newCheckRecord(planClock)); err == nil {
		t.Fatal("[AC-078] the store must refuse a stranger")
	}
	if rep := inspectPlanDirAt(dir, os.Getegid()); rep.State != PlanDirUnsafe {
		t.Fatalf("[AC-078] the check must refuse what the store refuses, got %+v", rep)
	}
}
