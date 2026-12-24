package diskhealth

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

func labelledDrive(serial, label string) models.DiskDriveRegistryEntry {
	return models.DiskDriveRegistryEntry{Serial: serial, Label: label, Model: "WDC", LastName: "sdc"}
}

func TestDISKHEALTH001_AC010_MessagesNameTheDriveByLabelAndSerial(t *testing.T) {
	since := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	missing := labelledDrive("S1", "parity")
	missing.MissingSince = &since

	cases := []struct {
		name string
		f    Finding
		want string
	}{
		{"smart failed", Finding{Kind: FindingSmartFailed, Drive: labelledDrive("S1", "d3")},
			"Disk d3 (serial S1, WDC, sdc) SMART health FAILED"},
		{"smart failed unlabelled", Finding{Kind: FindingSmartFailed, Drive: labelledDrive("S1", "")},
			"Disk serial S1 (WDC, sdc) SMART health FAILED"},
		{"bad sectors rose", Finding{Kind: FindingBadSectorsRose, Drive: labelledDrive("S1", "d3"), OldTotal: 3, NewTotal: 5},
			"Disk d3 (serial S1, WDC, sdc) bad sectors rose from 3 to 5 (+2)"},
		{"missing", Finding{Kind: FindingMissing, Drive: missing},
			"Disk parity (serial S1, WDC, sdc) is missing: not reported since 2026-12-24 9:30 AM UTC"},
		{"returned", Finding{Kind: FindingReturned, Drive: labelledDrive("S1", "parity")},
			"Disk parity (serial S1, WDC, sdc) is back"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Message(tc.f, nil))
		})
	}
}

func TestDISKHEALTH001_AC010_CombinedMissingMessageIsCappedAtMaxLength(t *testing.T) {
	few := []Finding{
		{Kind: FindingMissing, Drive: labelledDrive("S1", "d1")},
		{Kind: FindingMissing, Drive: labelledDrive("S2", "d2")},
	}
	assert.Equal(t, "2 drives missing on nas: d1 (serial S1, WDC, sdc); d2 (serial S2, WDC, sdc)",
		CombinedMissingMessage("nas", few))

	many := make([]Finding, 0, 100)
	for i := 0; i < 100; i++ {
		many = append(many, Finding{Kind: FindingMissing, Drive: labelledDrive(fmt.Sprintf("SERIAL%03d", i), "é"+strings.Repeat("x", 30))})
	}
	got := CombinedMissingMessage("nas", many)
	assert.Equal(t, MaxCombinedMessageLen, utf8.RuneCountInString(got), "capped at the combined message limit")
	assert.True(t, strings.HasPrefix(got, "100 drives missing on nas: "), "the count is never truncated away")
	assert.True(t, utf8.ValidString(got), "the cut must not split a rune")
}
