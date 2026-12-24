package diskhealth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDISKHEALTH001_AC011_ValidateLabel(t *testing.T) {
	valid := []struct{ name, in, want string }{
		{"plain", "d3", "d3"},
		{"trimmed", "  parity  ", "parity"},
		{"empty clears the label", "", ""},
		{"blank clears the label", "   ", ""},
		{"exactly 64 characters", strings.Repeat("x", MaxLabelLen), strings.Repeat("x", MaxLabelLen)},
		{"64 multi-byte characters", strings.Repeat("é", MaxLabelLen), strings.Repeat("é", MaxLabelLen)},
		{"inner space and punctuation", "bay 3 - left", "bay 3 - left"},
	}
	for _, tc := range valid {
		t.Run("accepts "+tc.name, func(t *testing.T) {
			got, err := ValidateLabel(tc.in)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	invalid := []struct {
		name string
		in   string
		want error
	}{
		{"65 characters", strings.Repeat("x", MaxLabelLen+1), ErrLabelTooLong},
		{"65 multi-byte characters", strings.Repeat("é", MaxLabelLen+1), ErrLabelTooLong},
		{"newline inside", "d3\nparity", ErrLabelNotPrintable},
		{"tab inside", "d3\tparity", ErrLabelNotPrintable},
		{"NUL", "d\x003", ErrLabelNotPrintable},
		{"escape", "d\x1b[31m3", ErrLabelNotPrintable},
		{"bidi override", "d3‮", ErrLabelNotPrintable},
		{"zero width space", "d​3", ErrLabelNotPrintable},
	}
	for _, tc := range invalid {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			_, err := ValidateLabel(tc.in)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}
