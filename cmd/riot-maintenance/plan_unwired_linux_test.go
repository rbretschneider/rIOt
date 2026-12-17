//go:build linux

package main

import (
	"bytes"
	"testing"
)

// The plan library (slice 8) added no capability line. Slice 9 wires Security only
// and announces version 4 with it (PATCH-DASH-001 ADD 4): a version is announced
// only when it is wired, and version 5 (slice 10) is not.
func TestUnwired_PD_S8_CapabilitiesLineIsUnchanged(t *testing.T) {
	const want = "request-versions=1,2,3,4\nextra-updaters=dietpi\n"
	if got := capabilitiesText(); got != want {
		t.Errorf("[S8] --capabilities prints %q, want %q", got, want)
	}
	var out bytes.Buffer
	if err := runWith([]string{"--capabilities"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("[S8] --capabilities output %q, want %q", out.String(), want)
	}
}
