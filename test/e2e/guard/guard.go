// Package guard decides whether the end-to-end self-update tests may touch the
// machine (AGENT-UPDATE-001 NFR-010, AD-015). The tests install, swap and
// remove real services, so they run only on a GitHub Actions runner, with an
// explicit flag, and never with the real signing key.
package guard

import (
	"errors"
	"fmt"
	"strings"
)

// Environment names read by Check.
const (
	EnvActions    = "GITHUB_ACTIONS"
	EnvInstall    = "RIOT_E2E_INSTALL"
	EnvRunnerOS   = "RUNNER_OS"
	EnvSigningKey = "AGENT_SIGNING_PRIVATE_KEY"
)

// ErrRefused is wrapped by every refusal.
var ErrRefused = errors.New("end-to-end install tests refused")

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, args...))
}

// Check returns nil only on a GitHub-hosted macOS or Windows runner with
// RIOT_E2E_INSTALL=1 and without the release signing key in the environment.
// getenv is os.Getenv in production; goos is runtime.GOOS.
func Check(getenv func(string) string, goos string) error {
	if getenv(EnvActions) != "true" {
		return refuse("%s is not \"true\": these tests install real services and run only on a GitHub Actions runner", EnvActions)
	}
	if getenv(EnvInstall) != "1" {
		return refuse("%s is not \"1\": the explicit flag is missing", EnvInstall)
	}
	switch goos {
	case "darwin":
		if getenv(EnvRunnerOS) != "macOS" {
			return refuse("%s is %q, want macOS on darwin", EnvRunnerOS, getenv(EnvRunnerOS))
		}
	case "windows":
		if getenv(EnvRunnerOS) != "Windows" {
			return refuse("%s is %q, want Windows on windows", EnvRunnerOS, getenv(EnvRunnerOS))
		}
	default:
		return refuse("%s is not a supported system (macOS and Windows only)", goos)
	}
	if strings.TrimSpace(getenv(EnvSigningKey)) != "" {
		return refuse("%s is set: the real signing key must never be present in a test run", EnvSigningKey)
	}
	return nil
}

// CheckTestKey refuses a public key that is the committed release key (or
// empty): every artifact of a test run must be signed with a key made for it.
func CheckTestKey(testPublicKey, committedPublicKey string) error {
	if strings.TrimSpace(testPublicKey) == "" {
		return refuse("the test public key is empty")
	}
	if testPublicKey == committedPublicKey {
		return refuse("the test public key equals the committed release key")
	}
	return nil
}
