package maintenance

import (
	"strings"
	"testing"
)

// Tests of the directory rule of AD-004 (C34, S8-11). The recorded dumps are the
// output of `apt-config dump` on both releases: as the image ships (docker-clean
// empties the two cache files), with apt's own defaults, and with the DietPi
// cache setting added.

func aptConfigDump(t *testing.T, rel, kind string) string {
	t.Helper()
	return mustRecording(t, rel, "aptconfig_"+kind+".stdout")
}

// editConfig replaces the line of name with the new line, or appends it, or
// removes it when line is empty and the name exists.
func editConfig(t *testing.T, text, name, line string) string {
	t.Helper()
	var out []string
	found := false
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.HasPrefix(l, name+" ") {
			found = true
			if line != "" {
				out = append(out, line)
			}
			continue
		}
		out = append(out, l)
	}
	if !found && line != "" {
		out = append(out, line)
	}
	return strings.Join(out, "\n") + "\n"
}

// Covers AC-061
func TestAptConfig_PD_AC061_ResolvedDirectories(t *testing.T) {
	for _, rel := range plainReleases {
		for _, kind := range []string{"default", "image", "dietpi"} {
			facts, err := checkAptConfig(PlanOutput{Stdout: aptConfigDump(t, rel, kind)})
			if err != nil {
				t.Errorf("[AC-061] %s/%s: a usual configuration was refused: %v", rel, kind, err)
			}
			if facts.DefaultReleaseSet || facts.DefaultReleaseScoped {
				t.Errorf("[AC-061] %s/%s: Default-Release reported on a host that has none: %+v", rel, kind, facts)
			}
		}
	}
}

// Covers AC-061
func TestAptConfig_PD_AC061_MovedDirectoriesRefuse(t *testing.T) {
	for _, rel := range plainReleases {
		base := aptConfigDump(t, rel, "image")
		diet := aptConfigDump(t, rel, "dietpi")
		cases := map[string]string{
			"lists moved":                    editConfig(t, base, "Dir::State::lists", `Dir::State::lists "/srv/lists";`),
			"lists relative elsewhere":       editConfig(t, base, "Dir::State::lists", `Dir::State::lists "other/";`),
			"state moved":                    editConfig(t, base, "Dir::State", `Dir::State "srv/apt";`),
			"status moved":                   editConfig(t, base, "Dir::State::status", `Dir::State::status "/srv/status";`),
			"extended states moved":          editConfig(t, base, "Dir::State::extended_states", `Dir::State::extended_states "/srv/ext";`),
			"archives moved":                 editConfig(t, base, "Dir::Cache::archives", `Dir::Cache::archives "/srv/archives";`),
			"cache moved, archives relative": editConfig(t, base, "Dir::Cache", `Dir::Cache "/srv/cache";`),
			"sourcelist moved":               editConfig(t, base, "Dir::Etc::sourcelist", `Dir::Etc::sourcelist "/srv/sources.list";`),
			"sourceparts moved":              editConfig(t, base, "Dir::Etc::sourceparts", `Dir::Etc::sourceparts "/srv/parts";`),
			"preferences moved":              editConfig(t, base, "Dir::Etc::preferences", `Dir::Etc::preferences "/srv/prefs";`),
			"preferencesparts moved":         editConfig(t, base, "Dir::Etc::preferencesparts", `Dir::Etc::preferencesparts "/srv/prefs.d";`),
			"etc moved":                      editConfig(t, base, "Dir::Etc", `Dir::Etc "srv/etc";`),
			"Dir moved":                      editConfig(t, base, "Dir", `Dir "/chroot";`),
			"Dir empty":                      editConfig(t, base, "Dir", `Dir "";`),
			"RootDir set":                    base + "RootDir \"/chroot\";\n",
			"pkgcache elsewhere":             editConfig(t, base, "Dir::Cache::pkgcache", `Dir::Cache::pkgcache "/srv/pkgcache.bin";`),
			"dietpi with pkgcache on":        editConfig(t, diet, "Dir::Cache::pkgcache", `Dir::Cache::pkgcache "pkgcache.bin";`),
			"dietpi with srcpkgcache on":     editConfig(t, diet, "Dir::Cache::srcpkgcache", `Dir::Cache::srcpkgcache "srcpkgcache.bin";`),
			"lists emptied":                  editConfig(t, base, "Dir::State::lists", `Dir::State::lists "";`),
			"archives emptied":               editConfig(t, base, "Dir::Cache::archives", `Dir::Cache::archives "";`),
			"status emptied":                 editConfig(t, base, "Dir::State::status", `Dir::State::status "";`),
			"lists missing":                  editConfig(t, base, "Dir::State::lists", ""),
			"status missing":                 editConfig(t, base, "Dir::State::status", ""),
			"Dir missing":                    editConfig(t, base, "Dir", ""),
			"Dir::Cache missing":             editConfig(t, base, "Dir::Cache", ""),
			"lists with dotdot":              editConfig(t, base, "Dir::State::lists", `Dir::State::lists "../apt/lists";`),
			"lists with dot":                 editConfig(t, base, "Dir::State::lists", `Dir::State::lists "./lists";`),
			"lists with tilde":               editConfig(t, base, "Dir::State::lists", `Dir::State::lists "~root/lists";`),
			"lists with double slash":        editConfig(t, base, "Dir::State::lists", `Dir::State::lists "/var/lib//apt/lists";`),
			"lists twice":                    base + `Dir::State::lists "lists/";` + "\n",
			"lists twice, other case":        base + `dir::state::LISTS "/srv";` + "\n",
			"lists other case":               editConfig(t, base, "Dir::State::lists", `dir::state::LISTS "/srv/x";`),
			"lists under Binary":             base + `Binary::apt-get::Dir::State::lists "/srv/lists";` + "\n",
			"Dir under Binary":               base + `Binary::apt-get::Dir "/chroot";` + "\n",
			"Dir::Cache under Binary":        base + `Binary::apt::Dir::Cache "/tmp/apt";` + "\n",
			"Dir::Etc under Binary":          base + `Binary::apt-get::Dir::Etc "srv";` + "\n",
			"RootDir under Binary":           base + `Binary::apt-get::RootDir "/chroot";` + "\n",
			"unreadable line":                base + "this is not a line\n",
			"value with a quote":             base + `Acquire::X "a"b";` + "\n",
			"control character":              base + "Acquire::X \"a\rb\";\n",
		}
		for name, text := range cases {
			_, err := checkAptConfig(PlanOutput{Stdout: text})
			if RefusalCode(err) != PlanRefusePlanUnverified {
				t.Errorf("[AC-061] %s/%s: err = %v, want %s", rel, name, err, PlanRefusePlanUnverified)
			}
		}
		// The command itself must have worked.
		for name, out := range map[string]PlanOutput{
			"exit 1":      {Stdout: base, ExitCode: 1},
			"cut":         {Stdout: base, StdoutCut: true},
			"timed out":   {Stdout: base, TimedOut: true},
			"interrupted": {Stdout: base, Interrupted: true},
			"empty":       {},
			"too large":   {Stdout: base + strings.Repeat("A::B \"c\";\n", MaxAptConfigBytes/8)},
		} {
			if _, err := checkAptConfig(out); RefusalCode(err) != PlanRefusePlanUnverified {
				t.Errorf("[AC-061] %s/%s: err = %v, want %s", rel, name, err, PlanRefusePlanUnverified)
			}
		}
	}
}

// Covers AC-061
func TestAptConfig_PD_AC061_AcceptedVariations(t *testing.T) {
	base := aptConfigDump(t, "trixie", "image")
	for name, text := range map[string]string{
		"one trailing slash on lists":   editConfig(t, base, "Dir::State::lists", `Dir::State::lists "lists/";`),
		"absolute lists":                editConfig(t, base, "Dir::State::lists", `Dir::State::lists "/var/lib/apt/lists";`),
		"absolute lists and slash":      editConfig(t, base, "Dir::State::lists", `Dir::State::lists "/var/lib/apt/lists/";`),
		"state absolute":                editConfig(t, base, "Dir::State", `Dir::State "/var/lib/apt";`),
		"names in another case":         editConfig(t, base, "Dir::State::lists", `DIR::state::Lists "lists/";`),
		"Dir with Binary other names":   base + `Binary::apt-get::APT::Get::Assume-Yes "false";` + "\n",
		"RootDir slash":                 base + `RootDir "/";` + "\n",
		"pkgcache absolute in cache":    editConfig(t, base, "Dir::Cache::pkgcache", `Dir::Cache::pkgcache "/var/cache/apt/pkgcache.bin";`),
		"pkgcache relative in cache":    editConfig(t, base, "Dir::Cache::pkgcache", `Dir::Cache::pkgcache "pkgcache.bin";`),
		"srcpkgcache relative in cache": editConfig(t, base, "Dir::Cache::srcpkgcache", `Dir::Cache::srcpkgcache "srcpkgcache.bin";`),
	} {
		if _, err := checkAptConfig(PlanOutput{Stdout: text}); err != nil {
			t.Errorf("[AC-061] %s: refused: %v", name, err)
		}
	}
}

// Covers AC-061, AC-075
func TestAptConfig_PD_AC061_DefaultReleaseIsReported(t *testing.T) {
	base := aptConfigDump(t, "trixie", "image")
	facts, err := checkAptConfig(PlanOutput{Stdout: base + `APT::Default-Release "stable";` + "\n"})
	if err != nil || !facts.DefaultReleaseSet || facts.DefaultReleaseScoped {
		t.Errorf("[AC-075] Default-Release: %+v, %v", facts, err)
	}
	facts, err = checkAptConfig(PlanOutput{Stdout: base + `Binary::apt-get::APT::Default-Release "stable";` + "\n"})
	if err != nil || facts.DefaultReleaseSet || !facts.DefaultReleaseScoped {
		t.Errorf("[AC-075] scoped Default-Release: %+v, %v", facts, err)
	}
	facts, err = checkAptConfig(PlanOutput{Stdout: base + `APT::Default-Release "";` + "\n"})
	if err != nil || facts.DefaultReleaseSet {
		t.Errorf("[AC-075] an empty Default-Release is unset: %+v, %v", facts, err)
	}
}
