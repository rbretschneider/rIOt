package maintenance

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Golden bytes of the version 2 (extra-updater) run. They were recorded from
// this package at v2.90.0, before PATCH-DASH-001 slice 1 changed the history
// handling, the start order and the hold time. A v2 request must still produce
// exactly these records, phases and commands (AD-006, rule 7 of section 12.4).
// Do not regenerate them from newer code.
const goldenV2Request = `{"version":2,"command_id":"3db2d182-61f4-4a4a-b515-243000a43d34","mode":"full","include_reboot_class":false,"extra_updaters":["dietpi"]}`

const (
	goldenV2Head  = `{"version":2,"command_id":"3db2d182-61f4-4a4a-b515-243000a43d34",`
	goldenV2Times = `"started_at":"2026-10-26T03:00:00Z","updated_at":"2026-10-26T03:00:00Z","finished_at":"2026-10-26T03:00:00Z",`
	goldenV2Run   = `"requested_extra_updaters":["dietpi"],"apt_outcome":"success","extra_updaters":[{"id":"dietpi","outcome":"success","exit_code":0,"started_at":"2026-10-26T03:00:00Z","finished_at":"2026-10-26T03:00:00Z","version_before":"9.20.1","version_after":"9.20.1","source_owner":"MichaIng","source_branch":"master"}]}`
	goldenV2Out   = `"output":"\n[configure]\n\n[audit]\n\n[check]\n\n[refresh]\n\n[upgrade]\n\n[audit]\n\n[check]\n\n[extra:dietpi]\ndietpi-update ok\n\n[extra:dietpi] full log: /var/lib/dietpi/logs/dietpi-update.log\n","output_truncated":false,`
	goldenV2Sum   = `"summary":"apt: succeeded; dietpi: succeeded\nPackage state verified; maintenance completed\ndietpi: succeeded; version 9.20.1 unchanged; source MichaIng/master; reboot required after DietPi: no; DietPi log: /var/lib/dietpi/logs/dietpi-update.log",`
	goldenV2Ok    = `"phase":"finished","outcome":"success","exit_code":0,"interrupted":false,`

	goldenDpkgConfigure = "apt:/usr/bin/dpkg --force-confold --force-confdef --configure -a"
	goldenDpkgAudit     = "apt:/usr/bin/dpkg --audit"
	goldenAptCheck      = "apt:/usr/bin/apt-get check"
	goldenAptRefresh    = "apt:/usr/bin/apt-get -o Acquire::Retries=0 update"
	goldenAptOpts       = "-y --no-remove -o DPkg::Lock::Timeout=120 -o Acquire::Retries=0 -o Dpkg::Options::=--force-confold -o Dpkg::Options::=--force-confdef "
)

type goldenV2Case struct {
	name       string
	mode       string
	reboot     bool
	fail       bool
	noPolicy   bool
	wantJSON   string
	wantPhases []string
	wantLog    []string
	wantSteps  int
}

func goldenV2Cases() []goldenV2Case {
	apt := func(action string) []string {
		return []string{goldenDpkgConfigure, goldenDpkgAudit, goldenAptCheck, goldenAptRefresh, "apt:/usr/bin/apt-get " + goldenAptOpts + action, goldenDpkgAudit, goldenAptCheck}
	}
	phases := []string{"accepted", "configure", "audit", "check", "refresh", "upgrade", "audit", "check"}
	return []goldenV2Case{
		{
			name: "full success", mode: "full", wantSteps: 1,
			wantJSON:   goldenV2Head + `"mode":"full","include_reboot_class":false,` + goldenV2Times + goldenV2Ok + goldenV2Sum + goldenV2Out + `"holds":{},"holds_released":false,"hold_cleanup_failed":false,` + goldenV2Run,
			wantPhases: append(append([]string(nil), phases...), "extra_wait:dietpi", "extra_run:dietpi", "finished"),
			wantLog:    append(apt("dist-upgrade"), "step:dietpi"),
		},
		{
			name: "security success", mode: "security", wantSteps: 1,
			wantJSON:   goldenV2Head + `"mode":"security","include_reboot_class":false,` + goldenV2Times + goldenV2Ok + goldenV2Sum + goldenV2Out + `"holds":{},"holds_released":false,"hold_cleanup_failed":false,` + goldenV2Run,
			wantPhases: append(append([]string(nil), phases...), "extra_wait:dietpi", "extra_run:dietpi", "finished"),
			wantLog:    append(apt("upgrade"), "step:dietpi"),
		},
		{
			name: "reboot-class success", mode: "full", reboot: true, wantSteps: 1,
			wantJSON:   goldenV2Head + `"mode":"full","include_reboot_class":true,` + goldenV2Times + goldenV2Ok + goldenV2Sum + goldenV2Out + `"holds":{"packages":["linux-image-generic"],"versions":{"linux-image-generic":"1"}},"holds_released":false,"hold_cleanup_failed":false,"version_changes":[{"package":"linux-image-generic","before":"1","after":"2"}],` + goldenV2Run,
			wantPhases: []string{"accepted", "hold_release", "configure", "audit", "check", "refresh", "upgrade", "audit", "check", "hold_restore", "extra_wait:dietpi", "extra_run:dietpi", "finished"},
			wantLog:    append(append(apt("dist-upgrade"), "holds:restore"), "step:dietpi"),
		},
		{
			name: "apt failure skips the updater", mode: "full", fail: true,
			wantJSON:   goldenV2Head + `"mode":"full","include_reboot_class":false,` + goldenV2Times + `"phase":"finished","outcome":"error","exit_code":100,"interrupted":false,"summary":"apt: failed; dietpi: skipped (apt_not_successful)\nupgrade failed: E: boom\ndietpi: skipped (apt_not_successful)","output":"\n[configure]\n\n[audit]\n\n[check]\n\n[refresh]\n\n[upgrade]\nE: boom","output_truncated":false,"holds":{},"holds_released":false,"hold_cleanup_failed":false,"requested_extra_updaters":["dietpi"],"apt_outcome":"error","extra_updaters":[{"id":"dietpi","outcome":"skipped","reason":"apt_not_successful","version_before":"9.20.1"}]}`,
			wantPhases: []string{"accepted", "configure", "audit", "check", "refresh", "upgrade", "finished"},
			wantLog:    apt("dist-upgrade")[:5],
		},
		{
			name: "updater not enabled", mode: "full", noPolicy: true,
			wantJSON:   goldenV2Head + `"mode":"full","include_reboot_class":false,` + goldenV2Times + goldenV2Ok + `"summary":"apt: succeeded; dietpi: skipped (not_enabled)\nPackage state verified; maintenance completed\ndietpi: skipped (not_enabled)","output":"\n[configure]\n\n[audit]\n\n[check]\n\n[refresh]\n\n[upgrade]\n\n[audit]\n\n[check]\n","output_truncated":false,"holds":{},"holds_released":false,"hold_cleanup_failed":false,"requested_extra_updaters":["dietpi"],"apt_outcome":"success","extra_updaters":[{"id":"dietpi","outcome":"skipped","reason":"not_enabled","version_before":"9.20.1"}]}`,
			wantPhases: append(append([]string(nil), phases...), "finished"),
			wantLog:    apt("dist-upgrade"),
		},
	}
}

func TestExecute_PD_AC027_V2Golden(t *testing.T) {
	for _, tc := range goldenV2Cases() {
		t.Run("[AC-027] v2 "+tc.name+" record, phases and commands are byte-identical to the v2.90.0 golden", func(t *testing.T) {
			g := newExtraRig(t)
			if tc.fail {
				g.runner.failAt[upgradeKey] = "E: boom"
			}
			if tc.noPolicy {
				g.policy = nil
			}
			req := v2Request(tc.mode)
			req.IncludeRebootClass = tc.reboot
			rec, _ := g.run(req)
			got, _ := json.Marshal(rec)
			if string(got) != tc.wantJSON {
				t.Errorf("record bytes changed\n got: %s\nwant: %s", got, tc.wantJSON)
			}
			var phases []string
			for _, r := range g.store.records {
				phases = append(phases, r.Phase)
			}
			if !reflect.DeepEqual(phases, tc.wantPhases) {
				t.Errorf("phases = %q, want %q", phases, tc.wantPhases)
			}
			if !reflect.DeepEqual(g.log, tc.wantLog) {
				t.Errorf("commands = %q, want %q", g.log, tc.wantLog)
			}
			if len(g.step.calls) != tc.wantSteps {
				t.Errorf("extra-updater steps = %d, want %d", len(g.step.calls), tc.wantSteps)
			}
			if tc.wantSteps == 1 {
				c := g.step.calls[0]
				if c.id != "dietpi" || c.spec.Path != "/boot/dietpi/dietpi-update" || !reflect.DeepEqual(c.spec.Args, []string{"1"}) || c.spec.Dir != "/" {
					t.Errorf("step = %q %q %q dir %q", c.id, c.spec.Path, c.spec.Args, c.spec.Dir)
				}
			}
		})
	}
	t.Run("[AC-027] a v2 request marshals to the golden bytes", func(t *testing.T) {
		got, _ := json.Marshal(v2Request("full"))
		if string(got) != goldenV2Request {
			t.Errorf("v2 request bytes = %s, want %s", got, goldenV2Request)
		}
	})
}
