package events

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/diskhealth"
)

// Debounce windows for the log lines of the registry paths (ADD AD-012, AD-015).
const (
	diskLogDebounce         = time.Hour
	diskRegistryCapKeySfx   = "disk_registry_cap"
	diskRegistryApplyKeySfx = "disk_registry_apply"
	diskRegistryLoadKeySfx  = "disk_registry_load"
)

// Value a boolean-style drive metric (SMART failed, drive missing) is
// evaluated with against its alert rule.
const driveFlagValue = 1

// driveEmitter turns the findings of one drive evaluation into events and
// notifications. It lives for one CheckDiskSmartAlerts call.
type driveEmitter struct {
	ctx      context.Context
	g        *Generator
	deviceID string
	hostname string
	plan     *diskhealth.Plan
	now      time.Time
	// durable says the plan's notified-at columns are the cooldown record
	// (registry loaded); otherwise cooldowns live in memory.
	durable bool
}

// pendingFinding is a finding that is past its cooldown, with the rule that
// matched it.
type pendingFinding struct {
	finding diskhealth.Finding
	rule    *models.AlertRule
}

// emitAll raises every finding, keeping to the per-evaluation notification cap
// (ADD AD-013): SMART and bad-sector findings first, then missing drives, one
// notification slot reserved for the missing group.
func (e *driveEmitter) emitAll() {
	var health, missing []pendingFinding
	for _, f := range e.plan.Findings {
		switch f.Kind {
		case diskhealth.FindingReturned:
			e.emitReturned(f)
		case diskhealth.FindingMissing:
			missing = e.appendIfDue(missing, f)
		default:
			health = e.appendIfDue(health, f)
		}
	}
	slots := diskhealth.MaxDriveNotificationsPerSnapshot
	if len(missing) > 0 {
		slots--
	}
	notified := e.emitHealth(health, slots)
	e.emitMissing(missing, diskhealth.MaxDriveNotificationsPerSnapshot-notified)
}

// appendIfDue adds the finding when it is past its cooldown.
func (e *driveEmitter) appendIfDue(list []pendingFinding, f diskhealth.Finding) []pendingFinding {
	rule := e.matchRule(f)
	if e.onCooldown(f, rule) {
		return list
	}
	return append(list, pendingFinding{finding: f, rule: rule})
}

// emitHealth raises SMART and bad-sector findings and returns how many
// notifications were sent. Findings beyond the slots are stored, not notified.
func (e *driveEmitter) emitHealth(pending []pendingFinding, slots int) int {
	sent := 0
	for _, p := range pending {
		notify := slots-sent > 0 && wantsNotification(p.rule)
		e.emit(p, notify)
		if notify {
			sent++
		}
	}
	return sent
}

// emitMissing raises missing-drive findings. When they do not all fit the
// remaining slots, the ones that do not fit become one combined event.
func (e *driveEmitter) emitMissing(pending []pendingFinding, slots int) {
	if len(pending) == 0 {
		return
	}
	if !wantsNotification(pending[0].rule) || len(pending) <= slots {
		for _, p := range pending {
			e.emit(p, wantsNotification(p.rule))
		}
		return
	}
	single := slots - 1
	for _, p := range pending[:single] {
		e.emit(p, true)
	}
	e.emitCombinedMissing(pending[single:])
}

// emitCombinedMissing raises one event and one notification for several
// missing drives, and records each of them as reported.
func (e *driveEmitter) emitCombinedMissing(pending []pendingFinding) {
	findings := make([]diskhealth.Finding, 0, len(pending))
	for _, p := range pending {
		findings = append(findings, p.finding)
		e.plan.RecordEmitted(p.finding, e.now)
	}
	rule := pending[0].rule
	ev := &models.Event{
		DeviceID:  e.deviceID,
		Type:      models.EventDiskMissing,
		Severity:  severityFor(rule, models.SeverityCrit),
		Message:   diskhealth.CombinedMissingMessage(e.hostname, findings),
		CreatedAt: e.now.UTC(),
	}
	e.g.createEventAndNotify(e.ctx, ev, rule, e.hostname, driveFlagValue)
}

// emit stores the finding's event, notifies when asked and the rule allows,
// and records the emission for the durable cooldown.
func (e *driveEmitter) emit(p pendingFinding, notify bool) {
	f := p.finding
	ev := &models.Event{
		DeviceID:  e.deviceID,
		Type:      eventTypeOf(f.Kind),
		Severity:  severityFor(p.rule, defaultSeverityOf(f.Kind)),
		Message:   diskhealth.Message(f, e.g.zone),
		CreatedAt: e.now.UTC(),
	}
	if notify {
		e.g.createEventAndNotify(e.ctx, ev, p.rule, e.hostname, valueOf(f))
	} else {
		e.g.createEvent(e.ctx, ev)
	}
	e.plan.RecordEmitted(f, e.now)
}

// emitReturned stores the info event of a returned drive; it is never notified.
func (e *driveEmitter) emitReturned(f diskhealth.Finding) {
	e.g.createEvent(e.ctx, &models.Event{
		DeviceID:  e.deviceID,
		Type:      models.EventDiskReturned,
		Severity:  models.SeverityInfo,
		Message:   diskhealth.Message(f, e.g.zone),
		CreatedAt: e.now.UTC(),
	})
}

func (e *driveEmitter) matchRule(f diskhealth.Finding) *models.AlertRule {
	return e.g.findMatchingRule(e.ctx, metricOf(f.Kind), e.deviceID, e.hostname, valueOf(f))
}

// onCooldown decides whether the finding is still inside its cooldown. SMART
// and missing findings use the registry's notified-at columns when they are
// loaded (they survive restarts, ADD AD-014); everything else, and the
// registry-less path, uses the in-memory cooldown.
func (e *driveEmitter) onCooldown(f diskhealth.Finding, rule *models.AlertRule) bool {
	cooldown := cooldownFor(f.Kind, rule)
	if last, ok := e.durableMark(f); ok {
		return last != nil && e.now.Sub(*last) < cooldown
	}
	return e.g.onCooldown(e.memoryKey(f, rule), cooldown)
}

// durableMark returns the stored notified-at of the finding, and whether this
// finding kind is decided from the registry columns at all.
func (e *driveEmitter) durableMark(f diskhealth.Finding) (*time.Time, bool) {
	if !e.durable || f.Unregistered {
		return nil, false
	}
	switch f.Kind {
	case diskhealth.FindingSmartFailed:
		return f.Drive.SmartNotifiedAt, true
	case diskhealth.FindingMissing:
		return f.Drive.MissingNotifiedAt, true
	}
	return nil, false
}

func (e *driveEmitter) memoryKey(f diskhealth.Finding, rule *models.AlertRule) string {
	id := f.Drive.Serial
	if f.Unregistered {
		id = "name:" + f.Drive.LastName
	}
	if rule != nil {
		return fmt.Sprintf("%s:rule:%d:%s", e.deviceID, rule.ID, id)
	}
	return fmt.Sprintf("%s:%s:%s", e.deviceID, eventTypeOf(f.Kind), id)
}

func wantsNotification(rule *models.AlertRule) bool {
	return rule != nil && rule.Notify
}

func severityFor(rule *models.AlertRule, fallback models.EventSeverity) models.EventSeverity {
	if rule != nil {
		return models.EventSeverity(rule.Severity)
	}
	return fallback
}

func cooldownFor(kind diskhealth.FindingKind, rule *models.AlertRule) time.Duration {
	if rule != nil {
		return time.Duration(rule.CooldownSeconds) * time.Second
	}
	switch kind {
	case diskhealth.FindingMissing:
		return diskhealth.DefaultMissingCooldown
	case diskhealth.FindingBadSectorsRose:
		return diskhealth.DefaultSectorsCooldown
	}
	return diskhealth.DefaultSmartCooldown
}

func eventTypeOf(kind diskhealth.FindingKind) models.EventType {
	switch kind {
	case diskhealth.FindingBadSectorsRose:
		return models.EventDiskBadSectors
	case diskhealth.FindingMissing:
		return models.EventDiskMissing
	case diskhealth.FindingReturned:
		return models.EventDiskReturned
	}
	return models.EventDiskSmartFailing
}

func metricOf(kind diskhealth.FindingKind) string {
	switch kind {
	case diskhealth.FindingBadSectorsRose:
		return diskhealth.MetricBadSectors
	case diskhealth.FindingMissing:
		return diskhealth.MetricMissing
	}
	return diskhealth.MetricSmartHealth
}

func defaultSeverityOf(kind diskhealth.FindingKind) models.EventSeverity {
	switch kind {
	case diskhealth.FindingBadSectorsRose:
		return models.SeverityWarning
	case diskhealth.FindingReturned:
		return models.SeverityInfo
	}
	return models.SeverityCrit
}

// valueOf is the number a finding is matched against its rule threshold with.
func valueOf(f diskhealth.Finding) float64 {
	if f.Kind == diskhealth.FindingBadSectorsRose {
		return float64(f.Increase())
	}
	return driveFlagValue
}

// logDebounced logs at most once per diskLogDebounce for the device and suffix.
func (g *Generator) logDebounced(deviceID, suffix string, log func()) {
	if !g.onCooldown(deviceID+":"+suffix, diskLogDebounce) {
		log()
	}
}

// planDrives loads the device's registry and evaluates the snapshot. ok is
// false when there is no registry or it could not be loaded; the caller then
// alerts on SMART FAILED from the snapshot alone.
func (g *Generator) planDrives(ctx context.Context, deviceID string, drives []models.DiskDrive) (diskhealth.Plan, bool) {
	if g.diskRegistry == nil {
		return diskhealth.Plan{}, false
	}
	entries, err := g.diskRegistry.ListByDevice(ctx, deviceID)
	if err != nil {
		g.logDebounced(deviceID, diskRegistryLoadKeySfx, func() {
			slog.Error("load disk registry", "device_id", deviceID, "error", err.Error())
		})
		return diskhealth.Plan{}, false
	}
	return diskhealth.Evaluate(diskhealth.EvaluateInput{Drives: drives, Entries: entries, Now: g.now()}), true
}

// snapshotPlan evaluates the snapshot with an empty registry: only SMART
// FAILED findings can result, and nothing is persisted.
func (g *Generator) snapshotPlan(drives []models.DiskDrive) diskhealth.Plan {
	return diskhealth.Evaluate(diskhealth.EvaluateInput{Drives: drives, Now: g.now()})
}

// persistRegistry writes the plan to the registry and reports a reached cap.
func (g *Generator) persistRegistry(ctx context.Context, deviceID string, plan *diskhealth.Plan) {
	if plan.CapReached {
		g.logDebounced(deviceID, diskRegistryCapKeySfx, func() {
			slog.Warn("disk registry full; new drives are not registered",
				"device_id", deviceID, "limit", diskhealth.MaxRegistryEntriesPerDevice)
		})
	}
	if err := g.diskRegistry.Apply(ctx, deviceID, plan.Writes); err != nil {
		g.logDebounced(deviceID, diskRegistryApplyKeySfx, func() {
			slog.Error("apply disk registry", "device_id", deviceID, "error", err.Error())
		})
	}
}

// checkDriveTemperatures evaluates disk_smart_temp rules; the message names the
// drive the way every drive message does.
func (g *Generator) checkDriveTemperatures(ctx context.Context, deviceID, hostname string, drives []models.DiskDrive, describe func(models.DiskDrive) string) {
	for _, d := range drives {
		if !d.SmartAvailable || d.SmartTemp == nil {
			continue
		}
		name := describe(d)
		g.evaluateMetric(ctx, deviceID, "disk_smart_temp", float64(*d.SmartTemp), hostname,
			models.EventDiskSmartTemp,
			func(val float64) string {
				return fmt.Sprintf("Disk %s temperature at %.0f°C", name, val)
			})
	}
}
