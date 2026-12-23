// Package stubserver is a small stand-in for the rIOt server, used by the
// end-to-end self-update tests (AGENT-UPDATE-001). It answers exactly what a
// real riot-agent asks for: registration, heartbeat, update check, release
// downloads, events and command reports. It records everything so a test can
// assert on it, and it can serve a changed file or queue a command.
//
// It listens on 127.0.0.1 only and holds no secret.
package stubserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// APIKey is the key the stub hands out at registration.
const APIKey = "stub-device-key"

// Event is one recorded agent event.
type Event struct {
	Seq      int
	At       time.Time
	DeviceID string
	models.AgentEvent
}

// Registration is one recorded registration.
type Registration struct {
	At time.Time
	models.DeviceRegistration
}

// Heartbeat is one recorded heartbeat.
type Heartbeat struct {
	At       time.Time
	DeviceID string
	Version  string
}

// Report is one recorded command report.
type Report struct {
	At        time.Time
	CommandID string
	models.CommandReport
}

// Server is the stub. Create it with New.
type Server struct {
	mu         sync.Mutex
	http       *http.Server
	listener   net.Listener
	releases   map[string]string // version -> folder holding the release files
	offer      string
	tamper     func(name string, data []byte) []byte
	commands   []models.CommandPayload
	regs       []Registration
	beats      []Heartbeat
	events     []Event
	reports    []Report
	checks     int
	downloads  []string
	deviceID   string
	nextCmdSeq int
}

// New starts the stub on a free local port.
func New() (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{listener: ln, releases: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.route)
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.http.Serve(ln) }()
	return s, nil
}

// URL is the base address to put in agent.yaml.
func (s *Server) URL() string { return "http://" + s.listener.Addr().String() }

// Close stops the server.
func (s *Server) Close() { _ = s.http.Close() }

// Publish makes the files of a release folder downloadable under a version.
// The folder holds riot-agent-<os>-<arch>[.exe], checksums.txt and checksums.txt.sig.
func (s *Server) Publish(version, dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases[version] = dir
}

// Offer sets the version the update check announces. "" announces none.
func (s *Server) Offer(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offer = version
}

// SetTamper sets a function that may change any served file; nil serves files unchanged.
func (s *Server) SetTamper(fn func(name string, data []byte) []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tamper = fn
}

// QueueCommand queues a command for the next heartbeat and returns its ID.
func (s *Server) QueueCommand(action string, params map[string]interface{}) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextCmdSeq++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.nextCmdSeq)
	if params == nil {
		params = map[string]interface{}{}
	}
	s.commands = append(s.commands, models.CommandPayload{CommandID: id, Action: action, Params: params})
	return id
}

// Registrations returns a copy of all registrations seen.
func (s *Server) Registrations() []Registration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Registration(nil), s.regs...)
}

// Heartbeats returns a copy of all heartbeats seen.
func (s *Server) Heartbeats() []Heartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Heartbeat(nil), s.beats...)
}

// Events returns a copy of all events seen, in arrival order.
func (s *Server) Events() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Event(nil), s.events...)
}

// EventsOfType returns the events of one type, e.g. "agent_update_failed".
func (s *Server) EventsOfType(t string) []Event {
	var out []Event
	for _, e := range s.Events() {
		if string(e.Type) == t {
			out = append(out, e)
		}
	}
	return out
}

// Reports returns the recorded reports of one command.
func (s *Server) Reports(commandID string) []Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Report
	for _, r := range s.reports {
		if r.CommandID == commandID {
			out = append(out, r)
		}
	}
	return out
}

// UpdateChecks is how many update checks were answered.
func (s *Server) UpdateChecks() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checks
}

// Downloads lists the files served so far (version/name).
func (s *Server) Downloads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.downloads...)
}

// DeviceID is the ID handed out at the first registration.
func (s *Server) DeviceID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deviceID
}

// LastHeartbeat returns the newest heartbeat, and false when there is none.
func (s *Server) LastHeartbeat() (Heartbeat, bool) {
	hb := s.Heartbeats()
	if len(hb) == 0 {
		return Heartbeat{}, false
	}
	return hb[len(hb)-1], true
}

// Reset forgets events, reports, heartbeats, downloads and queued commands (not releases, offer or tamper).
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events, s.reports, s.beats, s.downloads, s.commands = nil, nil, nil, nil, nil
	s.checks = 0
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && p == "/api/v1/devices/register":
		s.register(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/heartbeat"):
		s.heartbeat(w, r)
	case r.Method == http.MethodGet && p == "/api/v1/update/check":
		s.updateCheck(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/dl/"):
		s.download(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(p, "/events"):
		s.event(w, r)
	case r.Method == http.MethodPost && strings.Contains(p, "/commands/") && strings.HasSuffix(p, "/report"):
		s.report(w, r)
	case r.Method == http.MethodPost:
		// telemetry, docker events, logs: accepted and dropped
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 8<<20))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var reg models.DeviceRegistration
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&reg); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	id := reg.DeviceID
	if id == "" {
		id = s.deviceID
	}
	if id == "" {
		id = newID()
	}
	if s.deviceID == "" {
		s.deviceID = id
	}
	s.regs = append(s.regs, Registration{At: time.Now(), DeviceRegistration: reg})
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, models.DeviceRegistrationResponse{DeviceID: id, ShortID: id[:8], APIKey: APIKey})
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	var hb models.Heartbeat
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&hb)
	s.mu.Lock()
	s.beats = append(s.beats, Heartbeat{At: time.Now(), DeviceID: hb.DeviceID, Version: hb.Data.AgentVersion})
	cmds := s.commands
	s.commands = nil
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]interface{}{"status": "ok", "pending_commands": cmds})
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	current, goos, goarch := q.Get("version"), q.Get("os"), q.Get("arch")
	s.mu.Lock()
	s.checks++
	offer := s.offer
	_, published := s.releases[offer]
	s.mu.Unlock()
	resp := map[string]interface{}{"current_version": current}
	if offer == "" || !published {
		resp["latest_version"] = ""
		writeJSON(w, http.StatusOK, resp)
		return
	}
	suffix := goos + "-" + goarch
	base := s.URL() + "/dl/" + offer + "/"
	name := "riot-agent-" + suffix
	if goos == "windows" {
		name += ".exe"
	}
	resp["latest_version"] = offer
	resp["update_available"] = offer != current
	resp["assets"] = map[string]string{suffix: base + name}
	resp["checksum_url"] = base + "checksums.txt"
	resp["signature_url"] = base + "checksums.txt.sig"
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/dl/")
	version, name, ok := strings.Cut(rest, "/")
	if !ok || name == "" || strings.ContainsAny(name, `/\`) || name == ".." {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	dir := s.releases[version]
	tamper := s.tamper
	s.downloads = append(s.downloads, version+"/"+name)
	s.mu.Unlock()
	if dir == "" {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if tamper != nil {
		data = tamper(name, data)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	var evt models.AgentEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&evt); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	device := ""
	if len(parts) >= 4 {
		device = parts[3]
	}
	s.mu.Lock()
	s.events = append(s.events, Event{Seq: len(s.events) + 1, At: time.Now(), DeviceID: device, AgentEvent: evt})
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	var rep models.CommandReport
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&rep); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	id := ""
	if len(parts) >= 6 {
		id = parts[5]
	}
	s.mu.Lock()
	s.reports = append(s.reports, Report{At: time.Now(), CommandID: id, CommandReport: rep})
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, models.ReportResponse{CommandID: id, Result: models.ReportAccepted})
}
