package collectors

import "testing"

// Added by QA Engineer (PATCH-DASH-001 slice 8). The plan library takes this
// function as its only version order: it decides whether a change of the plan is
// an upgrade or a downgrade, and a wrong answer would let a downgrade pass as an
// upgrade. The expected signs below were produced by the real dpkg
// (dpkg --compare-versions, Debian 12) for epochs, tildes, plus signs, letters
// and revisions; they are the truth, not another copy of the algorithm.

// Covers AC-050, AC-047
func TestCompareDebVersion_PD_AC050_QA_AgreesWithDpkg(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.0-1", -1},
		{"1.0-1", "1.0-1+deb12u1", -1},
		{"1.0-1+deb12u1", "1.0-1+deb12u2", -1},
		{"1.0-1+deb12u2", "1.0-1+deb12u10", -1},
		{"1:1.0", "2.0", 1},
		{"2.0", "1:1.0", -1},
		{"0:1.0", "1.0", 0},
		{"1.0~rc1", "1.0", -1},
		{"1.0~rc1", "1.0~rc2", -1},
		{"1.0~~", "1.0~", -1},
		{"1.0~", "1.0", -1},
		{"1.0", "1.0+b1", -1},
		{"1.0+b1", "1.0+b2", -1},
		{"1.0+b2", "1.0+b10", -1},
		{"1.0-1+b1", "1.0-1", 1},
		{"1.0-1", "1.0-1~bpo12+1", 1},
		{"1.0-1~bpo12+1", "1.0-1", -1},
		{"1.0a", "1.0", 1},
		{"1.0", "1.0a", -1},
		{"1.0.1", "1.0a", 1},
		{"1.10", "1.9", 1},
		{"1.010", "1.10", 0},
		{"2.36.1-8+deb12u1", "2.36.1-8+deb12u2", -1},
		{"252.22-1~deb12u1", "252.26-1~deb12u2", -1},
		{"252.26-1~deb12u2", "252.26-1~deb12u2", 0},
		{"1:9.18.19-1~deb12u1", "1:9.18.24-1", -1},
		{"1:9.18.24-1", "9.19", 1},
		{"2.4.57-3", "2.4.57-3+b1", -1},
		{"1.0-1.1", "1.0-1", 1},
		{"1.0-1", "1.0-1.1", -1},
		{"1.0-1.1", "1.0-1.1~ubuntu1", 1},
		{"5.10.0-1", "5.10.0-1+rpt1", -1},
		{"5.10.0-1+rpt1", "5.10.0-1+rpt2", -1},
		{"1.2.3-4ubuntu1", "1.2.3-4", 1},
		{"1.2.3-4ubuntu1", "1.2.3-4ubuntu1.1", -1},
		{"1.2.3-4ubuntu1.1", "1.2.3-4ubuntu2", -1},
		{"1:1.2.3", "1:1.2.3-0", 0},
		{"10:1", "9:99", 1},
		{"1.0-0", "1.0", 0},
		{"1.0-0", "1.0-00", 0},
		{"1.0+dfsg-1", "1.0-1", 1},
		{"1.0+dfsg-1", "1.0.1-1", -1},
		{"1.0-1-2", "1.0-1-3", -1},
		{"a", "1", 1},
		{"1", "a", -1},
		{"a.b", "a-b", 1},
		{"0.9.9", "0.10", -1},
		{"00001", "1", 0},
		{"1+", "1", 1},
		{"1-", "1", 0},
	}
	for _, tc := range cases {
		if got := CompareDebVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("[AC-050] CompareDebVersion(%q, %q) = %d, dpkg says %d", tc.a, tc.b, got, tc.want)
		}
		if got := CompareDebVersion(tc.b, tc.a); got != -tc.want {
			t.Errorf("[AC-050] CompareDebVersion(%q, %q) = %d, dpkg says %d", tc.b, tc.a, got, -tc.want)
		}
	}
}
