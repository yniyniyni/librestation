// Package airplay manages shairport-sync in the Debian chroot over D-Bus and
// keeps AirPlay 2 state, volume synchronization, and playback controls.
package airplay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"voice/internal/led/proto"
)

const (
	DefaultName = "LibreStation"

	activeGrace = 3 * time.Second
	echoWindow  = 2 * time.Second
	maxInflight = 16
)

// State is AirPlay as the panel and API show it.
type State struct {
	On      bool   `json:"on"`
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Playing bool   `json:"playing"`
	Client  string `json:"client"`
	Track   string `json:"track"`
	Error   string `json:"error,omitempty"`
}

type stored struct {
	On   *bool  `json:"on,omitempty"`
	Name string `json:"name,omitempty"`
}

type sent struct {
	v  int
	at time.Time
}

// Runner starts and stops shairport-sync with a given display name.
type Runner interface {
	Start(name string) error
	Stop() error
}

// ProcConfig configures ProcRunner.
type ProcConfig struct {
	Chroot       string // e.g. /data/local/tmp/soloist/chroot.sh
	Bin          string // path inside chroot, e.g. /opt/airplay/shairport-sync
	ConfHostPath string // e.g. /data/local/tmp/soloist/rootfs/etc/shairport-sync.conf
	ConfPath     string // path inside chroot, e.g. /etc/shairport-sync.conf
	PulseServer  string // e.g. unix:/tmp/pulse.sock
	PulseSink    string // e.g. airplay
}

// ProcRunner supervises shairport-sync inside the Debian chroot.
type ProcRunner struct {
	cfg ProcConfig

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// NewProcRunner returns a Runner that writes shairport-sync.conf and runs
// shairport-sync via chroot.sh.
func NewProcRunner(cfg ProcConfig) *ProcRunner {
	if cfg.Bin == "" {
		cfg.Bin = "/opt/airplay/shairport-sync"
	}
	if cfg.ConfPath == "" {
		cfg.ConfPath = "/etc/shairport-sync.conf"
	}
	if cfg.PulseServer == "" {
		cfg.PulseServer = "unix:/tmp/pulse.sock"
	}
	if cfg.PulseSink == "" {
		cfg.PulseSink = "airplay"
	}
	return &ProcRunner{cfg: cfg}
}

// Start writes the config and starts (or restarts) the supervised shairport-sync process.
func (r *ProcRunner) Start(name string) error {
	if err := r.Stop(); err != nil {
		return err
	}
	conf := formatConfig(name, r.cfg.PulseServer, r.cfg.PulseSink)
	if err := os.MkdirAll(filepath.Dir(r.cfg.ConfHostPath), 0o755); err != nil {
		return err
	}
	tmp := r.cfg.ConfHostPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(conf), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, r.cfg.ConfHostPath); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.mu.Lock()
	r.cancel = cancel
	r.done = done
	r.mu.Unlock()

	go r.supervise(ctx, done)
	return nil
}

// Stop stops the supervised shairport-sync process and waits for it to exit.
func (r *ProcRunner) Stop() error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	r.cancel = nil
	r.done = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	return nil
}

func (r *ProcRunner) supervise(ctx context.Context, done chan struct{}) {
	defer close(done)
	for ctx.Err() == nil {
		cmd := exec.Command("sh", r.cfg.Chroot, r.cfg.Bin, "-c", r.cfg.ConfPath)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			log.Printf("airplay: start shairport-sync: %v", err)
		} else {
			waitCh := make(chan error, 1)
			go func() { waitCh <- cmd.Wait() }()
			select {
			case err := <-waitCh:
				if ctx.Err() == nil {
					log.Printf("airplay: shairport-sync exited: %v", err)
				}
			case <-ctx.Done():
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-waitCh:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-waitCh
				}
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func formatConfig(name, pulseServer, pulseSink string) string {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", " ").Replace(name)
	return fmt.Sprintf(`general = {
  name = "%s";
  output_backend = "pulseaudio";
  mdns_backend = "avahi";
  ignore_volume_control = "yes";
  dbus_service_bus = "system";
};

pulseaudio = {
  server = "%s";
  sink = "%s";
  application_name = "AirPlay";
};

sessioncontrol = {
  allow_session_interruption = "yes";
  session_timeout = 60;
};
`, esc, pulseServer, pulseSink)
}

// Config configures Manager.
type Config struct {
	DataPath string
	Bus      Bus
	Runner   Runner
	Now      func() time.Time
}

// Manager runs AirPlay 2 state, D-Bus events, and speaker volume/source callbacks.
type Manager struct {
	OnPlaying     func(playing bool)
	OnActive      func(active bool)
	OnVolume      func(v int)
	OnChange      func()
	OnLED         func(proto.Event)
	CurrentVolume func() int

	path   string
	bus    Bus
	runner Runner
	now    func() time.Time

	op sync.Mutex

	mu          sync.Mutex
	on          bool
	name        string
	active      bool
	playing     bool
	playerState string
	client      string
	track       string
	err         string
	activeAt    time.Time
	inflight    []sent
}

// New loads saved AirPlay settings from DataPath and constructs Manager.
func New(cfg Config) *Manager {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	m := &Manager{
		path:   cfg.DataPath,
		bus:    cfg.Bus,
		runner: cfg.Runner,
		now:    now,
		on:     true,
		name:   DefaultName,
	}
	s, err := load(cfg.DataPath)
	if err != nil {
		log.Printf("airplay: %v", err)
		m.err = err.Error()
	}
	if s.On != nil {
		m.on = *s.On
	}
	if s.Name != "" {
		m.name = s.Name
	}
	return m
}

// Run starts shairport-sync if enabled, watches D-Bus events, and emits periodic LED
// heartbeats while AirPlay is playing until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) {
	m.op.Lock()
	m.mu.Lock()
	on, name := m.on, m.name
	m.mu.Unlock()
	if on && m.runner != nil {
		if err := m.runner.Start(name); err != nil {
			m.setErr(err.Error())
		}
	}
	m.op.Unlock()

	if m.bus != nil {
		go m.bus.Watch(ctx, m.handleEvent, m.handleReady)
	}

	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if m.runner != nil {
				_ = m.runner.Stop()
			}
			return
		case <-t.C:
			m.mu.Lock()
			playing := m.playing
			m.mu.Unlock()
			if playing {
				m.led("playing")
			}
		}
	}
}

// State returns a snapshot of the current AirPlay state.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return State{
		On:      m.on,
		Name:    m.name,
		Active:  m.active,
		Playing: m.playing,
		Client:  m.client,
		Track:   m.track,
		Error:   m.err,
	}
}

// TurnOn enables AirPlay and starts shairport-sync.
func (m *Manager) TurnOn() error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	if m.on {
		m.mu.Unlock()
		return nil
	}
	name := m.name
	m.on = true
	m.saveLocked()
	m.mu.Unlock()
	var err error
	if m.runner != nil {
		err = m.runner.Start(name)
	}
	if err != nil {
		m.setErr(err.Error())
	} else {
		m.setErr("")
	}
	m.changed()
	return err
}

// TurnOff disables AirPlay, stops shairport-sync, and clears any active session.
func (m *Manager) TurnOff() error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	wasActive, wasPlaying := m.active, m.playing
	m.on = false
	m.active = false
	m.playing = false
	m.playerState = ""
	m.client = ""
	m.track = ""
	m.saveLocked()
	m.mu.Unlock()
	var err error
	if m.runner != nil {
		err = m.runner.Stop()
	}
	if err != nil {
		m.setErr(err.Error())
	} else {
		m.setErr("")
	}
	if wasPlaying && m.OnPlaying != nil {
		m.OnPlaying(false)
	}
	if wasActive {
		m.led("disconnect")
		if m.OnActive != nil {
			m.OnActive(false)
		}
	}
	m.changed()
	return err
}

// SetName changes the advertised AirPlay name and restarts shairport-sync if enabled.
func (m *Manager) SetName(name string) error {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	if m.name == name {
		m.mu.Unlock()
		return nil
	}
	m.name = name
	on := m.on
	m.saveLocked()
	m.mu.Unlock()
	var err error
	if on && m.runner != nil {
		err = m.runner.Start(name)
	}
	if err != nil {
		m.setErr(err.Error())
	} else {
		m.setErr("")
	}
	m.changed()
	return err
}

// Disconnect drops the active AirPlay session via D-Bus DropSession.
func (m *Manager) Disconnect() error {
	if m.bus == nil {
		return nil
	}
	return m.bus.Call(ifaceMain, "DropSession")
}

// Play sends RemoteControl.Play over D-Bus.
func (m *Manager) Play() error { return m.remote("Play") }

// Pause sends RemoteControl.Pause over D-Bus.
func (m *Manager) Pause() error { return m.remote("Pause") }

// Next sends RemoteControl.Next over D-Bus.
func (m *Manager) Next() error { return m.remote("Next") }

// Prev sends RemoteControl.Previous over D-Bus.
func (m *Manager) Prev() error { return m.remote("Previous") }

func (m *Manager) remote(method string) error {
	if m.bus == nil {
		return errors.New("airplay: dbus не настроен")
	}
	return m.bus.Call(ifaceRemote, method)
}

// SetVolume pushes speaker volume 0..100 to shairport-sync when an AirPlay session is active.
func (m *Manager) SetVolume(v int) error {
	v = min(max(v, 0), 100)
	m.mu.Lock()
	if !m.on || !m.active || m.bus == nil {
		m.mu.Unlock()
		return nil
	}
	now := m.now()
	if len(m.inflight) == maxInflight {
		m.inflight = m.inflight[1:]
	}
	m.inflight = append(m.inflight, sent{v: v, at: now})
	m.mu.Unlock()

	return m.bus.Call(ifaceRemote, "SetAirplayVolume", PercentToDB(v))
}

func (m *Manager) handleReady(ev BusEvent) {
	m.applyEvent(ev, true)
}

func (m *Manager) handleEvent(ev BusEvent) {
	m.applyEvent(ev, false)
}

func (m *Manager) applyEvent(ev BusEvent, initial bool) {
	now := m.now()
	var cbs []func()
	var pushSpeakerVol bool

	m.mu.Lock()
	if !m.on {
		m.mu.Unlock()
		return
	}
	prevActive := m.active
	prevPlaying := m.playing
	changed := false

	if ev.Active != nil && *ev.Active != m.active {
		m.active = *ev.Active
		changed = true
		if m.active {
			m.activeAt = now
			pushSpeakerVol = true
			cbs = append(cbs, func() {
				m.led("connect")
				if m.OnActive != nil {
					m.OnActive(true)
				}
			})
		} else {
			m.playerState = ""
			m.client = ""
			m.track = ""
			cbs = append(cbs, func() {
				m.led("disconnect")
				if m.OnActive != nil {
					m.OnActive(false)
				}
			})
		}
	}

	if m.active {
		if ev.PlayerState != nil && *ev.PlayerState != m.playerState {
			m.playerState = *ev.PlayerState
			changed = true
		}
		if ev.ClientName != nil && *ev.ClientName != m.client {
			m.client = *ev.ClientName
			changed = true
		}
		if ev.Track != nil && *ev.Track != m.track {
			m.track = *ev.Track
			changed = true
		}
	}

	nextPlaying := derivePlaying(m.active, m.playerState)
	if nextPlaying != prevPlaying {
		m.playing = nextPlaying
		changed = true
		p := nextPlaying
		cbs = append(cbs, func() {
			if m.OnPlaying != nil {
				m.OnPlaying(p)
			}
		})
	}

	var adoptVol *int
	if ev.VolumeDB != nil && m.active {
		v := DBToPercent(*ev.VolumeDB)
		live := m.inflight[:0]
		for _, x := range m.inflight {
			if now.Sub(x.at) < echoWindow {
				live = append(live, x)
			}
		}
		m.inflight = live
		matched := false
		for i, x := range m.inflight {
			if x.v == v {
				m.inflight = m.inflight[i+1:]
				matched = true
				break
			}
		}
		if !matched && len(m.inflight) == 0 {
			if initial || (!prevActive && m.active) || now.Sub(m.activeAt) < activeGrace {
				pushSpeakerVol = true
			} else {
				adoptVol = &v
			}
		}
	}
	m.mu.Unlock()

	if pushSpeakerVol && m.CurrentVolume != nil {
		cur := m.CurrentVolume()
		go func() {
			if err := m.SetVolume(cur); err != nil {
				log.Printf("airplay: push speaker volume: %v", err)
			}
		}()
	}
	if adoptVol != nil && m.OnVolume != nil {
		m.OnVolume(*adoptVol)
	}
	for _, cb := range cbs {
		cb()
	}
	if changed {
		m.changed()
	}
}

func derivePlaying(active bool, playerState string) bool {
	if !active {
		return false
	}
	switch playerState {
	case "Playing":
		return true
	case "Paused", "Stopped":
		return false
	default:
		// Sources without NowPlaying/RemoteControl (e.g. YouTube or macOS system audio)
		// report "" or "Not Available" while actively streaming audio.
		return true
	}
}

// DBToPercent converts shairport-sync's AirPlay dB scale (-30..0 dB, -144 mute) to 0..100.
func DBToPercent(db float64) int {
	if db <= -30.0 {
		return 0
	}
	if db >= 0.0 {
		return 100
	}
	return int(math.Round((db + 30.0) * 100.0 / 30.0))
}

// PercentToDB converts 0..100 volume to shairport-sync's AirPlay dB scale (-30..0 dB, -144 mute).
func PercentToDB(v int) float64 {
	if v <= 0 {
		return -144.0
	}
	if v >= 100 {
		return 0.0
	}
	return -30.0 + float64(v)*0.3
}

func (m *Manager) setErr(e string) {
	m.mu.Lock()
	m.err = e
	m.mu.Unlock()
}

func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

func (m *Manager) led(a string) {
	if m.OnLED != nil {
		m.OnLED(proto.Event{T: "airplay", A: a})
	}
}

func (m *Manager) saveLocked() {
	if m.path == "" {
		return
	}
	on := m.on
	if err := save(m.path, stored{On: &on, Name: m.name}); err != nil {
		log.Printf("airplay: %v", err)
		m.err = err.Error()
	}
}

func load(path string) (stored, error) {
	if path == "" {
		return stored{}, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return stored{}, nil
	}
	if err != nil {
		return stored{}, err
	}
	var s stored
	if err := json.Unmarshal(b, &s); err != nil {
		if e := os.Rename(path, path+".bad"); e != nil {
			return stored{}, fmt.Errorf("%s: %w; %v", path, err, e)
		}
		return stored{}, fmt.Errorf("%s: %w; kept as .bad", path, err)
	}
	return s, nil
}

func save(path string, s stored) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}
