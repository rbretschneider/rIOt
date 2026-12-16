package guard

import (
	"errors"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func good(goos string) map[string]string {
	os := "macOS"
	if goos == "windows" {
		os = "Windows"
	}
	return map[string]string{EnvActions: "true", EnvInstall: "1", EnvRunnerOS: os}
}

func TestGuard_AC043_RefusesInEachMissingCase(t *testing.T) {
	cases := []struct {
		name   string
		goos   string
		mutate func(map[string]string)
	}{
		{"not on GitHub Actions", "darwin", func(m map[string]string) { delete(m, EnvActions) }},
		{"GITHUB_ACTIONS is false", "darwin", func(m map[string]string) { m[EnvActions] = "false" }},
		{"flag missing", "windows", func(m map[string]string) { delete(m, EnvInstall) }},
		{"flag is not 1", "windows", func(m map[string]string) { m[EnvInstall] = "true" }},
		{"runner OS does not match darwin", "darwin", func(m map[string]string) { m[EnvRunnerOS] = "Linux" }},
		{"runner OS does not match windows", "windows", func(m map[string]string) { m[EnvRunnerOS] = "macOS" }},
		{"real signing key present", "darwin", func(m map[string]string) { m[EnvSigningKey] = "secret" }},
		{"linux is not supported", "linux", func(m map[string]string) { m[EnvRunnerOS] = "Linux" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := good(tc.goos)
			tc.mutate(m)
			err := Check(env(m), tc.goos)
			if err == nil {
				t.Fatal("the guard must refuse, but it allowed the run")
			}
			if !errors.Is(err, ErrRefused) {
				t.Fatalf("error %v does not wrap ErrRefused", err)
			}
		})
	}
}

func TestGuard_AC043_AllowsAHostedRunner(t *testing.T) {
	for _, goos := range []string{"darwin", "windows"} {
		if err := Check(env(good(goos)), goos); err != nil {
			t.Errorf("%s: a hosted runner with the flag must be allowed: %v", goos, err)
		}
	}
}

func TestGuard_AC043_TestKeyIsNeverTheReleaseKey(t *testing.T) {
	if err := CheckTestKey("abc", "abc"); err == nil {
		t.Error("the committed release key must be refused as a test key")
	}
	if err := CheckTestKey("", "abc"); err == nil {
		t.Error("an empty test key must be refused")
	}
	if err := CheckTestKey("xyz", "abc"); err != nil {
		t.Errorf("a different key must be accepted: %v", err)
	}
}
