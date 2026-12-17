//go:build linux

package maintenance

import (
	"os"
	"path/filepath"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6). Covers AC-078 and ADD S6-08: a stray file in the
// records directory must refuse the new actions with a line that names it. It must never crash the
// helper. readHistory cuts the ID off the name before it checks the length of the name, so a valid,
// root-owned record in a file named "a" (shorter than ".json") panics with a slice bound error.
// Was DEFECT QA6-D5 (fixed): the first subtest panicked before the fix.
func TestPlanStore_PD_AC078_ShortFileNamesRefuseAndNeverPanic(t *testing.T) {
	for _, name := range []string{"a", "abcd", ".json", "x.json", ".jso"} {
		t.Run(name, func(t *testing.T) {
			oldDir, newDir := planDirs(t)
			valid := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
			data, err := marshalPlan(valid)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(newDir, name), data, 0640); err != nil {
				t.Fatal(err)
			}
			s := openPlan(t, oldDir, newDir)
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("[AC-078] the store panicked on a file named %q: %v", name, r)
					}
				}()
				if err = s.Begin(newCheckRecord(planClock)); err == nil {
					t.Errorf("[AC-078] an entry named %q must refuse the new action", name)
				}
				if _, serr := s.CheckStarts(); serr == nil {
					t.Errorf("[AC-078] reading the starts must refuse for an entry named %q", name)
				}
			}()
		})
	}
}
