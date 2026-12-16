package maintenance

import (
	"errors"
	"strings"
	"testing"
)

func debianRow(t *testing.T, codename string) osRelease {
	t.Helper()
	if _, ok := archiveRowFor(osRelease{ID: "debian", Codename: codename}); !ok {
		t.Fatalf("no archive row for debian %s", codename)
	}
	return osRelease{ID: "debian", Codename: codename}
}

func TestOSRelease_PD_AC033_Parse(t *testing.T) {
	o, err := parseOSRelease("PRETTY_NAME=\"x y\"\nID=debian\nVERSION_CODENAME=trixie\n")
	if err != nil || o.ID != "debian" || o.Codename != "trixie" {
		t.Fatalf("[AC-033] os-release = %+v, %v", o, err)
	}
	o, err = parseOSRelease("ID=\"ubuntu\"\nVERSION_CODENAME='noble'\n")
	if err != nil || o.ID != "ubuntu" || o.Codename != "noble" {
		t.Fatalf("[AC-033] quoted os-release = %+v, %v", o, err)
	}
	for _, bad := range []string{"ID=Debian\n", "ID=de bian\n", "ID=\n", "VERSION_CODENAME=tri;xie\n", "ID=debian\x00\n", strings.Repeat("#", MaxOSReleaseBytes+1)} {
		_, err := parseOSRelease(bad)
		wantRefusal(t, err, PlanRefuseSecurityUnknown)
	}
}

func TestArchive_PD_AC033_ClosedTable(t *testing.T) {
	cases := []struct {
		o    osRelease
		ok   bool
		want archiveRow
	}{
		{osRelease{"debian", "trixie"}, true, archiveRow{Origin: "Debian", Label: "Debian-Security", Codename: "trixie-security"}},
		{osRelease{"ubuntu", "noble"}, true, archiveRow{Origin: "Ubuntu", Label: "Ubuntu", Suite: "noble-security"}},
		{osRelease{"raspbian", "bookworm"}, false, archiveRow{}},
		{osRelease{"debian", ""}, false, archiveRow{}},
		{osRelease{"", "bookworm"}, false, archiveRow{}},
		{osRelease{"linuxmint", "wilma"}, false, archiveRow{}},
	}
	for _, tc := range cases {
		row, ok := archiveRowFor(tc.o)
		if ok != tc.ok {
			t.Errorf("[AC-033] %+v: ok = %v, want %v", tc.o, ok, tc.ok)
			continue
		}
		if ok && (row.Origin != tc.want.Origin || row.Label != tc.want.Label || row.Codename != tc.want.Codename || row.Suite != tc.want.Suite) {
			t.Errorf("[AC-033] %+v: row %+v, want %+v", tc.o, row, tc.want)
		}
	}
}

func TestIndexTargets_PD_AC033_RecordedOutput(t *testing.T) {
	for _, rel := range plainReleases {
		targets, err := parseIndexTargets(recorded(t, rel, "indextargets"))
		if err != nil {
			t.Fatalf("[AC-033] %s: %v", rel, err)
		}
		if len(targets) != 2 {
			t.Fatalf("[AC-033] %s: %d targets, want 2", rel, len(targets))
		}
		sel, err := selectSecurityIndexes(debianRow(t, rel), targets)
		if err != nil {
			t.Fatalf("[AC-033] %s: %v", rel, err)
		}
		if len(sel.Counted) != 1 || sel.Counted[0].Filename != "/var/lib/apt/lists/_srv_sec_._Packages.lz4" {
			t.Errorf("[AC-033] %s: counted = %+v", rel, sel.Counted)
		}
		if !sel.CountedWithoutKey || sel.AnyKeyReported {
			t.Errorf("[AC-033][C-key] %s: the recording names no key; selection = %+v", rel, sel)
		}
		if len(sel.Dropped) != 0 {
			t.Errorf("[AC-033] %s: dropped = %+v", rel, sel.Dropped)
		}
	}
}

func TestIndexTargets_PD_AC033_RefusedOutput(t *testing.T) {
	const ok = "Filename: /var/lib/apt/lists/x_Packages\nOrigin: Debian\nCreated-By: Packages\n\n"
	bad := map[string]PlanOutput{
		"exit 100":         {Stdout: ok, ExitCode: 100},
		"cut":              {Stdout: ok, StdoutCut: true},
		"no filename":      {Stdout: "Origin: Debian\n\n"},
		"repeated key":     {Stdout: "Filename: /var/lib/apt/lists/x\nOrigin: A\nOrigin: B\n\n"},
		"no colon":         {Stdout: "Filename /var/lib/apt/lists/x\n\n"},
		"key with a space": {Stdout: "File name: x\n\n"},
		"line too long":    {Stdout: "Filename: " + strings.Repeat("x", maxIndexLine) + "\n\n"},
		"output too large": {Stdout: strings.Repeat("A: b\n\n", MaxIndexTargetsBytes/6+10)},
		"too many stanzas": {Stdout: strings.Repeat("Filename: /var/lib/apt/lists/x\n\n", MaxIndexTargets+1)},
		"timed out":        {Stdout: ok, TimedOut: true},
	}
	for name, out := range bad {
		if _, err := parseIndexTargets(out); err == nil {
			t.Errorf("[AC-033] %s must refuse", name)
		} else {
			wantRefusal(t, err, PlanRefuseSecurityUnknown)
		}
	}
}

func TestKeyRule_PD_AC033_SignedBy(t *testing.T) {
	row := debianRow(t, "trixie")
	const own = "/usr/share/keyrings/debian-archive-keyring.gpg"
	mk := func(file, signed string, has bool) indexTarget {
		return indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "trixie-security", CreatedBy: "Packages",
			Filename: "/var/lib/apt/lists/" + file, SignedBy: signed, HasSignedBy: has}
	}
	cases := []struct {
		name               string
		targets            []indexTarget
		counted, dropped   int
		withoutKey, anyKey bool
	}{
		{"proven key counts", []indexTarget{mk("a", own, true)}, 1, 0, false, true},
		{"foreign key is dropped", []indexTarget{mk("a", "/etc/apt/keyrings/evil.gpg", true), mk("b", own, true)}, 1, 1, false, true},
		{"only a foreign key", []indexTarget{mk("a", "/etc/apt/keyrings/evil.gpg", true)}, 0, 1, false, true},
		{"no key and no proof counts", []indexTarget{mk("a", "", false)}, 1, 0, true, false},
		{"no key beside a proven one is dropped", []indexTarget{mk("a", "", false), mk("b", own, true)}, 1, 1, false, true},
		{"empty key is a key that is not ours", []indexTarget{mk("a", "", true)}, 0, 1, false, true},
		{"two keys named is not ours", []indexTarget{mk("a", own+" /etc/apt/keyrings/x.gpg", true)}, 0, 1, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := selectSecurityIndexes(row, tc.targets)
			if err != nil {
				t.Fatal(err)
			}
			if len(sel.Counted) != tc.counted || len(sel.Dropped) != tc.dropped || sel.CountedWithoutKey != tc.withoutKey || sel.AnyKeyReported != tc.anyKey {
				t.Errorf("[AC-033] selection = %+v, want counted %d dropped %d withoutKey %v anyKey %v", sel, tc.counted, tc.dropped, tc.withoutKey, tc.anyKey)
			}
		})
	}
}

func TestKeyRule_PD_AC033_NoMatchingArchiveIsR13(t *testing.T) {
	row := debianRow(t, "trixie")
	_, err := selectSecurityIndexes(row, []indexTarget{{Origin: "Debian", Label: "Debian", Codename: "trixie", CreatedBy: "Packages", Filename: "/var/lib/apt/lists/x"}})
	wantRefusal(t, err, PlanRefuseSecurityUnknown)
	_, err = selectSecurityIndexes(row, nil)
	wantRefusal(t, err, PlanRefuseSecurityUnknown)
	_, err = selectSecurityIndexes(row, []indexTarget{{Origin: "Debian", Label: "Debian-Security", Codename: "trixie-security", CreatedBy: "Packages", Filename: "/etc/passwd"}})
	wantRefusal(t, err, PlanRefuseSecurityUnknown)
}

func TestKeyRule_PD_AC033_KeySentence(t *testing.T) {
	apt2, apt3 := "2.6.2", "3.0.4"
	sel := indexSelection{CountedWithoutKey: true}
	if got := sel.KeySentence(apt2, testCompare); got != KeyTextNotKnown {
		t.Errorf("[AC-033] apt 2 sentence = %q", got)
	}
	if got := sel.KeySentence(apt3, testCompare); got != KeyTextNotNamed {
		t.Errorf("[AC-033] apt 3 sentence = %q", got)
	}
	if got := (indexSelection{CountedWithoutKey: true, AnyKeyReported: true}).KeySentence(apt2, testCompare); got != KeyTextNotNamed {
		t.Errorf("[AC-033] sentence when another stanza reports a key = %q", got)
	}
	if got := (indexSelection{}).KeySentence(apt2, testCompare); got != "" {
		t.Errorf("[AC-033] every counted index has a key, sentence = %q, want empty", got)
	}
}

func TestListFile_PD_AC033_OnlyDirectChildren(t *testing.T) {
	good := []string{"/var/lib/apt/lists/_srv_sec_._Packages.lz4", "/var/lib/apt/lists/deb.debian.org_debian_dists_trixie_main_binary-amd64_Packages.xz"}
	bad := []string{"", "/var/lib/apt/lists/", "/var/lib/apt/lists/lock", "/var/lib/apt/lists/partial", "/var/lib/apt/lists/auxfiles",
		"/var/lib/apt/lists/../../etc/passwd", "/var/lib/apt/lists/a/b", "/etc/passwd", "var/lib/apt/lists/x", "/var/lib/apt/lists/.hidden",
		"/var/lib/apt/lists/a b", "/var/lib/apt/lists/a\nb", "/var/lib/apt/lists/" + strings.Repeat("x", 256), "/var/lib/apt/lists//x"}
	for _, p := range good {
		if !validListFile(p) {
			t.Errorf("[AC-033] %q must pass", p)
		}
	}
	for _, p := range bad {
		if validListFile(p) {
			t.Errorf("[AC-033] %q must fail", p)
		}
	}
}

func readOffers(t *testing.T, rel, file string, wanted ...string) *indexOffers {
	t.Helper()
	w := map[string]bool{}
	for _, n := range wanted {
		w[n] = true
	}
	offers := newIndexOffers()
	r := newIndexReader(w, offers, newListBudget(MaxIndexBytes))
	if _, err := r.Write([]byte(mustRecording(t, rel, file))); err != nil {
		t.Fatalf("%s/%s: %v", rel, file, err)
	}
	if err := r.finish(PlanOutput{}); err != nil {
		t.Fatalf("%s/%s: %v", rel, file, err)
	}
	return offers
}

func TestIndexReader_PD_AC033_RecordedPackagesList(t *testing.T) {
	for _, rel := range plainReleases {
		offers := readOffers(t, rel, "packages_sec.stdout", "sec-a", "plain-b")
		if !offers.Has("sec-a", "all", "2") {
			t.Errorf("[AC-033] %s: the security list must offer sec-a 2", rel)
		}
		if offers.Has("plain-b", "all", "2") {
			t.Errorf("[AC-033] %s: plain-b is not in the security list", rel)
		}
		main := readOffers(t, rel, "packages_main.stdout", "plain-b")
		if !main.Has("plain-b", "all", "2") {
			t.Errorf("[AC-033] %s: the main list must offer plain-b 2", rel)
		}
	}
}

func TestIndexReader_PD_AC033_ChunkedWritesGiveTheSameAnswer(t *testing.T) {
	text := mustRecording(t, "trixie", "packages_sec.stdout")
	for _, size := range []int{1, 2, 7, 64, len(text)} {
		offers := newIndexOffers()
		r := newIndexReader(map[string]bool{"sec-a": true}, offers, newListBudget(MaxIndexBytes))
		for i := 0; i < len(text); i += size {
			end := min(i+size, len(text))
			if _, err := r.Write([]byte(text[i:end])); err != nil {
				t.Fatalf("chunk %d: %v", size, err)
			}
		}
		if err := r.finish(PlanOutput{}); err != nil || !offers.Has("sec-a", "all", "2") {
			t.Errorf("[AC-033] chunk size %d: err %v, offers sec-a=%v", size, err, offers.Has("sec-a", "all", "2"))
		}
	}
}

func TestIndexReader_PD_AC033_HostileListsRefuse(t *testing.T) {
	const good = "Package: sec-a\nVersion: 2\nArchitecture: all\n\n"
	cases := map[string]string{
		"stanza without version":       "Package: sec-a\nArchitecture: all\n\n",
		"stanza repeats Package":       "Package: sec-a\nPackage: other\nVersion: 2\nArchitecture: all\n\n",
		"wanted name with bad version": "Package: sec-a\nVersion: 2;x\nArchitecture: all\n\n",
		"wanted name with bad arch":    "Package: sec-a\nVersion: 2\nArchitecture: ALL\n\n",
		"line that is no field":        good + "garbage\n\n",
		"no stanza at all":             "\n\n",
		"overlong field":               "Package: sec-a\nVersion: " + strings.Repeat("1", maxIndexLine) + "\nArchitecture: all\n\n",
	}
	for name, text := range cases {
		r := newIndexReader(map[string]bool{"sec-a": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
		_, err := r.Write([]byte(text))
		if err == nil {
			err = r.finish(PlanOutput{})
		}
		if err == nil {
			t.Errorf("[AC-033] %s must refuse", name)
		}
	}
	// A stanza of a package that is not installed is not looked at beyond its fields.
	r := newIndexReader(map[string]bool{"sec-a": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	if _, err := r.Write([]byte("Package: Weird_Name\nVersion: x y\nArchitecture: all\n\n" + good)); err != nil || r.finish(PlanOutput{}) != nil {
		t.Errorf("[AC-033] a stanza of an unrelated package with odd values must be skipped, err %v", err)
	}
}

func TestIndexReader_PD_AC033_LimitStopsTheRead(t *testing.T) {
	r := newIndexReader(map[string]bool{}, newIndexOffers(), newListBudget(64))
	_, err := r.Write([]byte(strings.Repeat("Package: aaaa\nVersion: 1\nArchitecture: all\n\n", 4)))
	if !errors.Is(err, errIndexTooLarge) {
		t.Fatalf("[AC-033] err = %v, want errIndexTooLarge", err)
	}
	if _, err = r.Write([]byte("x")); err == nil {
		t.Error("[AC-033] a reader that failed must keep failing")
	}
}

func TestOffers_PD_AC034_OfferPerPackageIsBounded(t *testing.T) {
	o := newIndexOffers()
	var err error
	for i := 0; i <= maxOffersPerPackage; i++ {
		err = o.add("aa", "all", strings.Repeat("1", 1)+strings.Repeat(".1", i))
	}
	if err == nil {
		t.Error("[AC-034] more than the allowed versions of one package must be refused")
	}
}

func TestLeftOut_PD_AC034_CountsAndReasons(t *testing.T) {
	state := stateFrom(t, "amd64", "in-t\tall\t1\tinstall\tinstalled\nheldp\tall\t1\thold\tinstalled\nfam\tall\t1\tinstall\tinstalled\nother\tall\t1\tinstall\tinstalled\nonlydrop\tall\t1\tinstall\tinstalled\ncurrent\tall\t5\tinstall\tinstalled\n")
	counted, dropped := newIndexOffers(), newIndexOffers()
	for _, n := range []string{"in-t", "heldp", "fam", "other"} {
		_ = counted.add(n, "all", "2")
	}
	_ = counted.add("current", "all", "5")
	_ = dropped.add("onlydrop", "all", "2")
	why := map[string]LeftOut{"heldp": {Name: "heldp", Reason: LeftOutHeld}, "fam": {Name: "fam", Reason: LeftOutFamily, Detail: "x"}}
	sum := computeLeftOut(state, counted, dropped, true, map[string]bool{"in-t:all": true}, why, testCompare)
	got := map[string]string{}
	for _, it := range sum.Items {
		got[it.Name] = it.Reason
	}
	want := map[string]string{"heldp": LeftOutHeld, "fam": LeftOutFamily, "other": LeftOutOther, "onlydrop": LeftOutUncounted}
	if len(got) != len(want) {
		t.Fatalf("[AC-034] left out = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("[AC-034] %s: reason %q, want %q", k, got[k], v)
		}
	}
	if sum.Count() != 4 || sum.NoneAvailableProven() {
		t.Errorf("[AC-034] count %d, none proven %v", sum.Count(), sum.NoneAvailableProven())
	}
	for i := 1; i < len(sum.Items); i++ {
		if sum.Items[i-1].Name > sum.Items[i].Name {
			t.Errorf("[AC-034] items are not sorted: %v", sum.Items)
		}
	}
}

func TestLeftOut_PD_AC034_NoneAvailableNeedsProof(t *testing.T) {
	state := stateFrom(t, "amd64", "a-pkg\tall\t1\tinstall\tinstalled\n")
	empty := newIndexOffers()
	if s := computeLeftOut(state, empty, empty, false, nil, nil, testCompare); !s.NoneAvailableProven() {
		t.Error("[AC-034] nothing offered, nothing dropped: none available is proven")
	}
	if s := computeLeftOut(state, empty, empty, true, nil, nil, testCompare); s.NoneAvailableProven() {
		t.Error("[AC-034] a dropped list means that none available is not proven")
	}
}

func TestOffers_PD_AC034_HigherVersionAcrossAll(t *testing.T) {
	o := newIndexOffers()
	_ = o.add("p-one", "all", "2")
	_ = o.add("p-two", "i386", "2")
	cases := []struct {
		name, arch, installed string
		want                  bool
	}{
		{"p-one", "amd64", "1", true}, {"p-one", "all", "1", true}, {"p-one", "amd64", "2", false}, {"p-one", "amd64", "3", false},
		{"p-two", "i386", "1", true}, {"p-two", "amd64", "1", false}, {"p-two", "all", "1", true}, {"nothere", "amd64", "1", false},
	}
	for _, tc := range cases {
		if got := o.OffersHigher(tc.name, tc.arch, tc.installed, testCompare); got != tc.want {
			t.Errorf("[AC-034] OffersHigher(%s,%s,%s) = %v, want %v", tc.name, tc.arch, tc.installed, got, tc.want)
		}
	}
}

func TestSources_PD_AC034_Labels(t *testing.T) {
	cases := map[string]string{"https://security.debian.org/debian-security": "security.debian.org", "http://deb.debian.org/debian": "deb.debian.org", "file:/srv/main": "file:/srv/main"}
	for site, want := range cases {
		got := sourceLabel(site)
		if got != want && got == "" {
			t.Errorf("[AC-034] label of %q is empty", site)
		}
		if len(got) > MaxSourceLabelBytes {
			t.Errorf("[AC-034] label of %q is %d bytes", site, len(got))
		}
	}
	if got := sourceLabel("evil\x1b[31m.example/"); strings.ContainsAny(got, "\x1b\n") {
		t.Errorf("[AC-034] label %q holds a control character", got)
	}
	if got := sourceLabel(strings.Repeat("a", 1000)); len(got) > MaxSourceLabelBytes {
		t.Errorf("[AC-034] long label is %d bytes", len(got))
	}
}

func FuzzIndexTargets_PD_AC033(f *testing.F) {
	f.Add(mustRecordingF("trixie", "indextargets.stdout"))
	f.Add("Filename: /var/lib/apt/lists/x\nSigned-By: /a\n\n")
	f.Fuzz(func(t *testing.T, text string) {
		targets, err := parseIndexTargets(PlanOutput{Stdout: text})
		if err != nil {
			return
		}
		row := debianRow(t, "trixie")
		sel, err := selectSecurityIndexes(row, targets)
		if err != nil {
			return
		}
		for _, tg := range append(append([]indexTarget{}, sel.Counted...), sel.Dropped...) {
			if !validListFile(tg.Filename) {
				t.Fatalf("[AC-033] selected file %q lies outside the lists directory", tg.Filename)
			}
		}
	})
}

func FuzzIndexReader_PD_AC033(f *testing.F) {
	f.Add("Package: sec-a\nVersion: 2\nArchitecture: all\n\n", 3)
	f.Add("Package: x\nVersion: 1\n\n\n", 1)
	f.Fuzz(func(t *testing.T, text string, chunk int) {
		if chunk < 1 {
			chunk = 1
		}
		offers := newIndexOffers()
		r := newIndexReader(map[string]bool{"sec-a": true, "aa": true}, offers, newListBudget(1<<16))
		for i := 0; i < len(text); i += chunk {
			if _, err := r.Write([]byte(text[i:min(i+chunk, len(text))])); err != nil {
				return
			}
		}
		if r.finish(PlanOutput{}) != nil {
			return
		}
		for _, list := range offers.byName {
			for _, e := range list {
				if !ValidArch(e.arch) || !ValidPackageVersion(e.version) {
					t.Fatalf("[AC-033] accepted offer %+v", e)
				}
			}
		}
	})
}

func FuzzOSRelease_PD_AC033(f *testing.F) {
	f.Add("ID=debian\nVERSION_CODENAME=trixie\n")
	f.Fuzz(func(t *testing.T, text string) {
		o, err := parseOSRelease(text)
		if err != nil {
			return
		}
		if (o.ID != "" && !plainWord(o.ID)) || (o.Codename != "" && !plainWord(o.Codename)) {
			t.Fatalf("[AC-033] accepted %+v", o)
		}
	})
}
