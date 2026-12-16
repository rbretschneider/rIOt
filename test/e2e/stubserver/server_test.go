package stubserver

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

func post(t *testing.T, url string, body interface{}) *http.Response {
	t.Helper()
	data, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestStub_RegistersAndKeepsOneDeviceID(t *testing.T) {
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var first, second models.DeviceRegistrationResponse
	r1 := post(t, s.URL()+"/api/v1/devices/register", models.DeviceRegistration{Hostname: "h", AgentVersion: "9.0.1"})
	_ = json.NewDecoder(r1.Body).Decode(&first)
	r1.Body.Close()
	r2 := post(t, s.URL()+"/api/v1/devices/register", models.DeviceRegistration{Hostname: "h", AgentVersion: "9.0.2", DeviceID: first.DeviceID})
	_ = json.NewDecoder(r2.Body).Decode(&second)
	r2.Body.Close()
	if first.DeviceID == "" || first.DeviceID != second.DeviceID {
		t.Fatalf("device id changed between registrations: %q then %q", first.DeviceID, second.DeviceID)
	}
	if got := len(s.Registrations()); got != 2 {
		t.Fatalf("registrations recorded = %d; want 2", got)
	}
}

func TestStub_HeartbeatDeliversQueuedCommandOnce(t *testing.T) {
	s, _ := New()
	defer s.Close()
	id := s.QueueCommand("agent_update", nil)
	for i, want := range []int{1, 0} {
		resp := post(t, s.URL()+"/api/v1/devices/d1/heartbeat", models.Heartbeat{DeviceID: "d1"})
		var body struct {
			Pending []models.CommandPayload `json:"pending_commands"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if len(body.Pending) != want {
			t.Fatalf("heartbeat %d delivered %d commands; want %d", i, len(body.Pending), want)
		}
		if want == 1 && body.Pending[0].CommandID != id {
			t.Fatalf("delivered command %q; want %q", body.Pending[0].CommandID, id)
		}
	}
}

func TestStub_UpdateCheckAndTamperedDownload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "riot-agent-windows-amd64.exe"), []byte("agent-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := New()
	defer s.Close()
	s.Publish("9.0.2", dir)
	s.Offer("9.0.2")
	resp, err := http.Get(s.URL() + "/api/v1/update/check?version=9.0.1&os=windows&arch=amd64")
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		Latest string            `json:"latest_version"`
		Avail  bool              `json:"update_available"`
		Assets map[string]string `json:"assets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if !info.Avail || info.Latest != "9.0.2" || info.Assets["windows-amd64"] == "" {
		t.Fatalf("unexpected check answer: %+v", info)
	}
	get := func() string {
		r, err := http.Get(info.Assets["windows-amd64"])
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	if got := get(); got != "agent-bytes" {
		t.Fatalf("download = %q; want the file unchanged", got)
	}
	s.SetTamper(func(name string, data []byte) []byte { return append([]byte{'X'}, data...) })
	if got := get(); got != "Xagent-bytes" {
		t.Fatalf("tampered download = %q; want the changed file", got)
	}
	s.Offer("")
	resp, _ = http.Get(s.URL() + "/api/v1/update/check?version=9.0.1&os=windows&arch=amd64")
	var none struct {
		Latest string `json:"latest_version"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&none)
	resp.Body.Close()
	if none.Latest != "" {
		t.Fatalf("with no offer latest_version = %q; want empty", none.Latest)
	}
}

func TestStub_RecordsEventsAndReports(t *testing.T) {
	s, _ := New()
	defer s.Close()
	post(t, s.URL()+"/api/v1/devices/d1/events", models.AgentEvent{Type: models.EventAgentUpdateFailed, Message: "boom"}).Body.Close()
	post(t, s.URL()+"/api/v1/devices/d1/commands/c1/report", models.CommandReport{Kind: models.ReportKindAck}).Body.Close()
	if ev := s.EventsOfType("agent_update_failed"); len(ev) != 1 || ev[0].DeviceID != "d1" || ev[0].Message != "boom" {
		t.Fatalf("event not recorded as expected: %+v", ev)
	}
	if rep := s.Reports("c1"); len(rep) != 1 || rep[0].Kind != models.ReportKindAck {
		t.Fatalf("report not recorded as expected: %+v", rep)
	}
}
