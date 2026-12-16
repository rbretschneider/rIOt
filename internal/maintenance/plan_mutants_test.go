package maintenance

import (
	"testing"
)

// Tests for the survivors of the QA mutation run of slice 8 that are not
// equivalent mutants: the comparison of the installed packages with T. A
// mutation that drops the check of the old version, or forgets that a package
// was held, must fail one of these.

func verifyFixture(t *testing.T) (before *dpkgState, target *planTarget) {
	t.Helper()
	before = qaState(t,
		qaRow("foo", "amd64", "1", "install"),
		qaRow("kept", "amd64", "5", "hold"),
		qaRow("bar", "amd64", "3", "install"))
	_, changes := qaPlan(t, before, qaInst("foo", "1", "2", "amd64")+qaConf("foo", "2", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	return before, &planTarget{Changes: changes}
}

// Covers AC-049
func TestVerify_PD_AC049_NoDifferenceWhenTheInstallDidExactlyT(t *testing.T) {
	before, target := verifyFixture(t)
	after := qaState(t, qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install"))
	if diff := verifyInstalled(before, after, target); len(diff) != 0 {
		t.Errorf("[AC-049] the exact result differs: %v", diff)
	}
}

// ver-before-old: T says foo moves from 9, but dpkg had it at 1. The target does
// not describe this host, so nothing about the result can be trusted.
// Covers AC-049
func TestVerify_PD_AC049_TheOldVersionOfTMustBeTheInstalledOne(t *testing.T) {
	before, target := verifyFixture(t)
	target.Changes[0].Old = "9"
	after := qaState(t, qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install"))
	if diff := verifyInstalled(before, after, target); !hasString(diff, "foo") {
		t.Errorf("[AC-049] a change whose old version is not the installed one passed: %v", diff)
	}
	// And a change of a package that was not installed at all.
	target.Changes[0].Old = "1"
	target.Changes[0].Name, target.Changes[0].Token, target.Changes[0].Arch = "ghost", "ghost", "amd64"
	after = qaState(t, qaRow("foo", "amd64", "1", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install"), qaRow("ghost", "amd64", "2", "install"))
	if diff := verifyInstalled(before, after, target); !hasString(diff, "ghost") {
		t.Errorf("[AC-049] a change of a package that was not installed passed: %v", diff)
	}
}

// ver-expect-held: a package that was held before must still be held after, and
// a hold that appears or disappears is a difference.
// Covers AC-049
func TestVerify_PD_AC049_HoldsMustNotChange(t *testing.T) {
	before, target := verifyFixture(t)
	for name, rows := range map[string][]string{
		"a hold was lifted": {qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "install"), qaRow("bar", "amd64", "3", "install")},
		"a hold was set":    {qaRow("foo", "amd64", "2", "hold"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install")},
		"bar was held":      {qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "hold")},
	} {
		after := qaState(t, rows...)
		if diff := verifyInstalled(before, after, target); len(diff) == 0 {
			t.Errorf("[AC-049] %s: no difference reported", name)
		}
	}
	// The held state of a changed package carries over: foo held before and after.
	heldBefore := qaState(t, qaRow("foo", "amd64", "1", "hold"), qaRow("bar", "amd64", "3", "install"))
	_, changes := qaPlan(t, heldBefore, qaInst("foo", "1", "2", "amd64")+qaConf("foo", "2", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	held := &planTarget{Changes: changes}
	same := qaState(t, qaRow("foo", "amd64", "2", "hold"), qaRow("bar", "amd64", "3", "install"))
	if diff := verifyInstalled(heldBefore, same, held); len(diff) != 0 {
		t.Errorf("[AC-049] a changed package that stays held differs: %v", diff)
	}
	lost := qaState(t, qaRow("foo", "amd64", "2", "install"), qaRow("bar", "amd64", "3", "install"))
	if diff := verifyInstalled(heldBefore, lost, held); !hasString(diff, "foo") {
		t.Errorf("[AC-049] a changed package that lost its hold passed: %v", diff)
	}
}

// Covers AC-049
func TestVerify_PD_AC049_AnyOtherChangeIsNamed(t *testing.T) {
	before, target := verifyFixture(t)
	for name, tc := range map[string]struct {
		rows []string
		want string
	}{
		"another package moved": {[]string{qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "4", "install")}, "bar"},
		"a package vanished":    {[]string{qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold")}, "bar"},
		"a package appeared":    {[]string{qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install"), qaRow("extra", "amd64", "1", "install")}, "extra"},
		"foo did not move":      {[]string{qaRow("foo", "amd64", "1", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install")}, "foo"},
		"foo moved elsewhere":   {[]string{qaRow("foo", "amd64", "3", "install"), qaRow("kept", "amd64", "5", "hold"), qaRow("bar", "amd64", "3", "install")}, "foo"},
		"a package unfinished":  {[]string{qaRow("foo", "amd64", "2", "install"), qaRow("kept", "amd64", "5", "hold"), "bar\tamd64\t3\tinstall\thalf-configured\n"}, "bar"},
	} {
		after := qaState(t, tc.rows...)
		if diff := verifyInstalled(before, after, target); !hasString(diff, tc.want) {
			t.Errorf("[AC-049] %s: difference %v does not name %s", name, diff, tc.want)
		}
	}
}
