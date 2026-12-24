package diskhealth

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestDISKHEALTH001_Sanitize(t *testing.T) {
	cases := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"plain text is unchanged", "WDC WUH721414ALE6L4", MaxModelLen, "WDC WUH721414ALE6L4"},
		{"NUL is removed", "AB\x00CD", MaxSerialLen, "ABCD"},
		{"control characters are dropped", "AB\x07\x1bC\nD\tE", MaxSerialLen, "ABCDE"},
		{"bidi override (Cf) is dropped", "AB‮CD", MaxSerialLen, "ABCD"},
		{"zero width space (Cf) is dropped", "AB​CD", MaxSerialLen, "ABCD"},
		{"line and paragraph separators are dropped", "A B C", MaxSerialLen, "ABC"},
		{"surrounding space is trimmed", "  ABC  ", MaxSerialLen, "ABC"},
		{"inner space is kept", "A B", MaxSerialLen, "A B"},
		{"invalid UTF-8 is repaired", "A\xffB", MaxSerialLen, "A�B"},
		{"only unprintable leaves empty", "\x00​ \t", MaxSerialLen, ""},
		{"truncates to the rune limit", strings.Repeat("a", 200), MaxSerialLen, strings.Repeat("a", MaxSerialLen)},
		{"zero limit yields empty", "abc", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, Sanitize(tc.in, tc.max))
		})
	}
}

func TestDISKHEALTH001_SanitizeTruncatesOnRuneBoundaries(t *testing.T) {
	got := Sanitize(strings.Repeat("é", 100), MaxNameLen)

	assert.Equal(t, MaxNameLen, utf8.RuneCountInString(got), "limit is in runes, not bytes")
	assert.True(t, utf8.ValidString(got), "a multi-byte rune must never be split")
}
