package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAC026_ManualUpdateDecisionTable(t *testing.T) {
	cases := []struct {
		state, family string
		manual        bool
	}{
		{SelfUpdateYes, OSFamilyMacOS, false},
		{SelfUpdateYes, OSFamilyWindows, false},
		{SelfUpdateYes, OSFamilyLinux, false},
		{SelfUpdateNo, OSFamilyLinux, true},
		{SelfUpdateNo, "", true},
		{SelfUpdateNo, OSFamilyMacOS, true},
		{SelfUpdateNotReported, OSFamilyMacOS, true},
		{SelfUpdateNotReported, OSFamilyWindows, true},
		{SelfUpdateNotReported, OSFamilyLinux, false},
		{SelfUpdateNotReported, "", false},
	}
	for _, c := range cases {
		if got := ManualUpdate(c.state, c.family); got != c.manual {
			t.Errorf("ManualUpdate(%q, %q) = %v, want %v", c.state, c.family, got, c.manual)
		}
	}
}

func TestAC026_StoredSelfUpdate(t *testing.T) {
	cases := []struct {
		name          string
		in            *SelfUpdateReport
		state, reason string
	}{
		{"absent", nil, "", ""},
		{"supported drops reason", &SelfUpdateReport{Supported: true, Reason: "no_launcher"}, "yes", ""},
		{"known reason", &SelfUpdateReport{Reason: "launcher_too_old"}, "no", "launcher_too_old"},
		{"unknown token", &SelfUpdateReport{Reason: "<script>"}, "no", "unknown"},
		{"empty reason", &SelfUpdateReport{}, "no", "unknown"},
		{"too long", &SelfUpdateReport{Reason: strings.Repeat("a", 65)}, "no", "unknown"},
	}
	for _, c := range cases {
		s, r := StoredSelfUpdate(c.in)
		if s != c.state || r != c.reason {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.name, s, r, c.state, c.reason)
		}
	}
}

func TestAC026_ComputedFieldsInJSON(t *testing.T) {
	d := Device{OSFamily: OSFamilyMacOS}
	d.SetSelfUpdate(&SelfUpdateReport{Reason: SelfUpdateReasonNoLauncher})
	raw, _ := json.Marshal(d)
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["manual_update"] != true || m["manual_update_reason"] != "no_launcher" {
		t.Errorf("computed fields wrong: %s", raw)
	}
	if _, ok := m["self_update"]; ok {
		t.Errorf("stored column must not be sent: %s", raw)
	}
	d.SetSelfUpdate(&SelfUpdateReport{Supported: true})
	if d.ManualUpdate || d.ManualUpdateReason != "" {
		t.Errorf("supported device must not be manual: %+v", d)
	}
}

func TestAC026_NotReportedKeepsNoReason(t *testing.T) {
	d := Device{OSFamily: OSFamilyWindows}
	d.ComputeManualUpdate()
	if !d.ManualUpdate || d.ManualUpdateReason != "" {
		t.Errorf("old windows agent: manual=%v reason=%q, want true and empty", d.ManualUpdate, d.ManualUpdateReason)
	}
}
