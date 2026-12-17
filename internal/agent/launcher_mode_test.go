package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

func envMap(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func layoutIn(t *testing.T) func() (launchproto.Layout, error) {
	l := launchproto.LayoutIn("windows", t.TempDir())
	return func() (launchproto.Layout, error) { return l, nil }
}

func TestLauncherModeAC026_CapabilityDecisionTable(t *testing.T) {
	id := strings.Repeat("a", 32)
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want *models.SelfUpdateReport
	}{
		{"linux sends nothing", "linux", nil, nil},
		{"no launcher", "windows", map[string]string{}, &models.SelfUpdateReport{Reason: "no_launcher"}},
		{"launcher yes", "darwin", map[string]string{launchproto.EnvProtocol: "1", launchproto.EnvLaunchID: id, launchproto.EnvSelfUpdate: "yes"}, &models.SelfUpdateReport{Supported: true}},
		{"launcher no, unsafe", "windows", map[string]string{launchproto.EnvProtocol: "1", launchproto.EnvLaunchID: id, launchproto.EnvSelfUpdate: "no", launchproto.EnvReason: "unsafe_folder", launchproto.EnvDetail: `C:\x`}, &models.SelfUpdateReport{Reason: "unsafe_folder"}},
		{"launcher no, strange reason", "windows", map[string]string{launchproto.EnvProtocol: "1", launchproto.EnvLaunchID: id, launchproto.EnvSelfUpdate: "no", launchproto.EnvReason: "<script>"}, &models.SelfUpdateReport{Reason: "unknown"}},
		{"protocol too old", "windows", map[string]string{launchproto.EnvProtocol: "0", launchproto.EnvLaunchID: id, launchproto.EnvSelfUpdate: "yes"}, &models.SelfUpdateReport{Reason: "launcher_too_old"}},
		{"protocol not a number", "windows", map[string]string{launchproto.EnvProtocol: "x", launchproto.EnvLaunchID: id}, &models.SelfUpdateReport{Reason: "launcher_too_old"}},
		{"bad launch id is unmanaged", "windows", map[string]string{launchproto.EnvProtocol: "1", launchproto.EnvLaunchID: "zz"}, &models.SelfUpdateReport{Reason: "no_launcher"}},
	}
	for _, c := range cases {
		a := &Agent{}
		a.initLauncherMode(c.goos, envMap(c.env), layoutIn(t))
		assert.Equal(t, c.want, a.selfUpdateReport(), c.name)
	}
}

func TestLauncherModeAD007_EnvironmentIsReadOnceAndRemoved(t *testing.T) {
	t.Setenv(launchproto.EnvProtocol, "1")
	t.Setenv(launchproto.EnvLaunchID, strings.Repeat("b", 32))
	t.Setenv(launchproto.EnvSelfUpdate, "yes")
	t.Setenv(launchproto.EnvFailedVersion, "v2.0.0")
	a := &Agent{}
	a.initLauncherMode("windows", os.Getenv, layoutIn(t))
	assert.True(t, a.canSelfUpdate())
	assert.Equal(t, "2.0.0", a.su.launcher.failed, "the failed version is normalised")
	for _, k := range []string{launchproto.EnvProtocol, launchproto.EnvLaunchID, launchproto.EnvSelfUpdate, launchproto.EnvFailedVersion} {
		assert.Empty(t, os.Getenv(k), "%s is removed so children do not inherit it", k)
	}
}

func TestLauncherModeAC041_RegistrationJSONIsCompatibleBothWays(t *testing.T) {
	a := &Agent{}
	a.initLauncherMode("windows", envMap(nil), layoutIn(t))
	reg := models.DeviceRegistration{Hostname: "h", Arch: "amd64", SelfUpdate: a.selfUpdateReport()}
	raw, err := json.Marshal(reg)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"self_update":{"supported":false,"reason":"no_launcher"}`)
	var old struct {
		Hostname string `json:"hostname"`
		Arch     string `json:"arch"`
	}
	require.NoError(t, json.Unmarshal(raw, &old), "an old decoder ignores the new field")
	assert.Equal(t, "h", old.Hostname)

	linux := models.DeviceRegistration{Hostname: "h", SelfUpdate: (&Agent{}).selfUpdateReport()}
	raw, _ = json.Marshal(linux)
	assert.NotContains(t, string(raw), "self_update", "a Linux agent registers exactly as before")
}

func TestLauncherModeAD006_ConfirmationIsWrittenOnceWithLaunchIDAndPID(t *testing.T) {
	h := newMgdHarness(t)
	h.a.confirmLauncher()
	var c launchproto.Confirm
	require.NoError(t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FileConfirm), &c))
	assert.Equal(t, h.a.su.launcher.launchID, c.LaunchID)
	assert.Equal(t, os.Getpid(), c.PID)
	assert.Equal(t, "1.0.0", c.AgentVersion)
	require.NoError(t, os.Remove(h.layout.StatePath(launchproto.FileConfirm)))
	h.a.confirmLauncher()
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FileConfirm), "once per process")

	u := newMgdHarness(t)
	u.a.su.launcher = &launcherMode{}
	u.a.confirmLauncher()
	assert.NoFileExists(t, u.layout.StatePath(launchproto.FileConfirm), "an unmanaged agent writes nothing")
}

func TestLauncherModeAC037_ConfirmationTimeIsClampedAndWarnedOnce(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	for _, c := range []struct {
		in   *int
		want int
	}{{nil, 5}, {intp(1), 2}, {intp(4), 4}, {intp(60), 7}} {
		cfg := &Config{}
		if c.in != nil {
			cfg.Agent.UpdateConfirmMinutes = limitOf(*c.in)
		}
		assert.Equal(t, c.want, cfg.Limits().UpdateConfirmMinutes)
	}
	cfg := &Config{}
	cfg.Agent.UpdateConfirmMinutes = limitOf(60)
	cfg.Validate()
	assert.Equal(t, 1, strings.Count(buf.String(), "agent.update_confirm_minutes"), "one log line for a corrected value")
	buf.Reset()
	ok := &Config{}
	ok.Agent.UpdateConfirmMinutes = limitOf(4)
	ok.Validate()
	assert.Empty(t, buf.String())
}

func intp(i int) *int { return &i }

func TestLauncherModeAC037_SettingSurvivesTheAgentRewritingItsConfig(t *testing.T) {
	var cfg Config
	require.NoError(t, yaml.Unmarshal([]byte("agent:\n  update_confirm_minutes: 60\n"), &cfg))
	path := filepath.Join(t.TempDir(), "agent.yaml")
	require.NoError(t, cfg.Save(path))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "update_confirm_minutes: 60", "what the operator wrote is written back")
	var again Config
	require.NoError(t, yaml.Unmarshal(data, &again))
	assert.Equal(t, 7, again.Limits().UpdateConfirmMinutes)
}

func TestLauncherModeAD010_NoLauncherMeansOldBehaviour(t *testing.T) {
	a := &Agent{}
	assert.Nil(t, a.selfUpdateReport())
	assert.False(t, a.launcherManaged())
	assert.Nil(t, a.stdinEnded(), "no pipe is watched without a launcher")
	assert.True(t, errors.Is(errUpdateScheduled, errUpdateScheduled))
}
