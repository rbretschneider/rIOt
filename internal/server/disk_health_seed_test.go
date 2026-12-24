package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/events"
)

func TestDISKHEALTH001_AC014_FreshInstallSeedsTheThreeDiskRules(t *testing.T) {
	want := []models.AlertRule{
		{Name: "Disk SMART Failing", Metric: "disk_smart_health", Operator: "==", Threshold: 1, Severity: "critical", CooldownSeconds: 3600, TemplateID: "disk_smart_failing"},
		{Name: "Disk Bad Sectors Rising", Metric: "disk_bad_sectors", Operator: ">", Threshold: 0, Severity: "warning", CooldownSeconds: 3600, TemplateID: "disk_bad_sectors"},
		{Name: "Disk Missing", Metric: "disk_missing", Operator: "==", Threshold: 1, Severity: "critical", CooldownSeconds: 86400, TemplateID: "disk_missing"},
	}
	byMetric := map[string]models.AlertRule{}
	for _, r := range defaultAlertRules() {
		byMetric[r.Metric] = r
	}

	for _, w := range want {
		got, ok := byMetric[w.Metric]
		require.True(t, ok, "the seed must include a %s rule", w.Metric)
		assert.Equal(t, w.Name, got.Name)
		assert.Equal(t, w.Operator, got.Operator, "%s operator", w.Metric)
		assert.Equal(t, w.Threshold, got.Threshold, "%s threshold", w.Metric)
		assert.Equal(t, w.Severity, got.Severity, "%s severity", w.Metric)
		assert.Equal(t, w.CooldownSeconds, got.CooldownSeconds, "%s cooldown", w.Metric)
		assert.Equal(t, w.TemplateID, got.TemplateID, "%s template", w.Metric)
		assert.True(t, got.Enabled && got.Notify, "%s is enabled and notifies", w.Metric)
		assert.Empty(t, got.IncludeDevices+got.ExcludeDevices, "%s has no device scope", w.Metric)
	}
}

func TestDISKHEALTH001_AC014_SeededDiskRulesMatchTheirTemplates(t *testing.T) {
	templates := map[string]models.AlertTemplate{}
	for _, tpl := range events.AlertTemplates() {
		templates[tpl.ID] = tpl
	}

	for _, r := range defaultAlertRules() {
		if r.TemplateID != "disk_smart_failing" && r.TemplateID != "disk_bad_sectors" && r.TemplateID != "disk_missing" {
			continue
		}
		tpl, ok := templates[r.TemplateID]
		require.True(t, ok, "template %s must exist in AlertTemplates", r.TemplateID)
		assert.Equal(t, tpl.Metric, r.Metric, "%s metric", r.TemplateID)
		assert.Equal(t, tpl.Operator, r.Operator, "%s operator", r.TemplateID)
		assert.Equal(t, tpl.Threshold, r.Threshold, "%s threshold", r.TemplateID)
		assert.Equal(t, tpl.Severity, r.Severity, "%s severity", r.TemplateID)
		assert.Equal(t, tpl.CooldownSeconds, r.CooldownSeconds, "%s cooldown", r.TemplateID)
	}
}
