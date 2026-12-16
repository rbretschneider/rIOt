package models

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOSInfo_DEVICE_OS_001_Family(t *testing.T) {
	for _, tc := range []struct{ id, name, want string }{
		{"debian", "debian 13.8", OSFamilyLinux},
		{"raspbian", "raspbian 12", OSFamilyLinux},
		{"darwin", "darwin 15.6.1", OSFamilyMacOS},
		{"Microsoft Windows 11 Pro", "Microsoft Windows 11 Pro 10.0.26200", OSFamilyWindows},
		{"", "Microsoft Windows Server 2025", OSFamilyWindows},
		{"freebsd", "freebsd 14", ""},
		{"  ", "", ""},
	} {
		if got := (&OSInfo{ID: tc.id, Name: tc.name}).Family(); got != tc.want {
			t.Errorf("Family(id %q, name %q) = %q, want %q", tc.id, tc.name, got, tc.want)
		}
	}
	if got := (*OSInfo)(nil).Family(); got != "" {
		t.Errorf("nil Family = %q, want empty", got)
	}
}

func TestOSInfo_DEVICE_OS_001_DisplayNameIsBounded(t *testing.T) {
	got := (&OSInfo{Name: "a\x00b\xff" + strings.Repeat("é", 200)}).DisplayName()
	if len(got) > maxOSNameLen || !utf8.ValidString(got) || strings.ContainsRune(got, 0) {
		t.Errorf("DisplayName = %d bytes, valid=%v: %q", len(got), utf8.ValidString(got), got)
	}
	if (*OSInfo)(nil).DisplayName() != "" {
		t.Error("nil DisplayName is not empty")
	}
}
