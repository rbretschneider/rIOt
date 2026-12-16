//go:build linux

package main

import (
	"bytes"
	"testing"
)

// Slice 8 adds no capability line (PATCH-DASH-001 ADD 4, slice 8): a later slice
// announces the new modes, and only when they are wired.
func TestUnwired_PD_AC070_CapabilitiesLineIsUnchanged(t *testing.T) {
	const want = "request-versions=1,2\nextra-updaters=dietpi\n"
	if got := capabilitiesText(); got != want {
		t.Errorf("[AC-070] --capabilities prints %q, want %q", got, want)
	}
	var out bytes.Buffer
	if err := runWith([]string{"--capabilities"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("[AC-070] --capabilities output %q, want %q", out.String(), want)
	}
}
