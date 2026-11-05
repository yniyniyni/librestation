// Package bt keeps the speaker's Bluetooth sink: on or off, visible for a while,
// the paired devices and which of them plays. It drives the root helper BtCtl and
// takes events from the event app.
package bt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"voice/internal/led/proto"
)

const (
	// VisibleFor is how long the speaker stays visible to new devices, unless one
	// connects first. Android's own timeout does not work on this firmware.
	VisibleFor  = 5 * time.Minute
	DefaultName = "LibreStation"

	maxName = 248 // bytes, the Bluetooth limit
)

// Device is a paired device.
type Device struct {
	Addr      string `json:"addr"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	Playing   bool   `json:"playing"`
}

// State is Bluetooth as the panel shows it.
type State struct {
	On           bool      `json:"on"`
	Visible      bool      `json:"visible"`
	VisibleUntil time.Time `json:"visible_until,omitzero"`
	Name         string    `json:"name"`
	Devices      []Device  `json:"devices"`
	Err          string    `json:"error,omitempty"`
}

// stored is what lives on disk.
type stored struct {
	On   *bool  `json:"on,omitempty"`
	Name string `json:"name,omitempty"`
}

var errUnavailable = errors.New("Bluetooth недоступен")

var addrRE = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){5}$`)

// Manager keeps the Bluetooth state and the visibility timer. Its callbacks are
// set before Run and called without its locks held.
type Manager struct {
	OnPlaying func(addr string, playing bool) // a device started or stopped playing
	OnVolume  func(v int)                     // the phone's volume, 0..100
	OnLED     func(proto.Event)
	OnChange  func() // anything the panel shows
	Say       func(on bool)

	path string
	ctl  Ctl
	now  func() time.Time

	op sync.Mutex // one change and its helper commands at a time

	mu      sync.Mutex
	on      bool
	name    string
	until   time.Time // visible until; zero when not visible
	devices []Device
	err     string
}

// New loads path ({"on":bool,"name":string}); a missing file means on, named
// DefaultName.
func New(path string, ctl Ctl, now func() time.Time) *Manager {
	m := &Manager{path: path, ctl: ctl, now: now, on: true, name: DefaultName}
	s, err := load(path)
	if err != nil {
		log.Printf("bt: %v", err)
		m.err = err.Error()
	}
	if s.On != nil {
		m.on = *s.On
	}
	if s.Name != "" {
		m.name = s.Name
	}
	if r, ok := ctl.(interface{ OnRestart(func()) }); ok {
		r.OnRestart(m.reapply)
	}
	return m
}

// Run applies the saved state, then ends visibility on time and sends the LED
// state every second until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.reapply()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.tick()
		}
	}
}

// reapply sends the name and the mode and reads the devices again: at startup
// and after the helper was replaced.
func (m *Manager) reapply() {
	m.op.Lock()
	m.mu.Lock()
	cmds := []string{"name " + m.name, m.modeLocked()}
	m.mu.Unlock()
	err := m.send(cmds...)
	var cbs []func()
	if err == nil {
		cbs = m.resync()
	}
	m.op.Unlock()
	m.run(cbs)
}

func (m *Manager) tick() {
	now := m.now()
	m.mu.Lock()
	expired := !m.until.IsZero() && !now.Before(m.until)
	var led string
	switch {
	case m.playingLocked() != "":
		led = "playing"
	case !m.until.IsZero() && !expired:
		led = "visible"
	}
	m.mu.Unlock()
	if expired {
		m.op.Lock()
		m.mu.Lock()
		var cmds []string
		if !m.until.IsZero() && !m.now().Before(m.until) {
			m.until = time.Time{}
			cmds = append(cmds, m.modeLocked())
		}
		m.mu.Unlock()
		m.send(cmds...)
		m.op.Unlock()
		if cmds != nil {
			log.Printf("bt: visibility over")
			m.changed()
		}
	}
	if led != "" {
		m.led(led)
	}
}

// TurnOn turns Bluetooth on; visible also makes the speaker visible for
// VisibleFor.
func (m *Manager) TurnOn(visible bool) error {
	m.op.Lock()
	m.mu.Lock()
	m.on = true
	if visible {
		m.until = m.now().Add(VisibleFor)
	}
	m.saveLocked()
	cmds := []string{"name " + m.name, m.modeLocked()}
	m.mu.Unlock()
	err := m.send(cmds...)
	m.op.Unlock()
	m.changed()
	if err == nil {
		m.say(true)
	}
	return err
}

// TurnOff disconnects the device on and lets nothing connect or find the speaker.
// The adapter itself stays on: the remote and BLE live on it.
func (m *Manager) TurnOff() error {
	m.op.Lock()
	m.mu.Lock()
	m.on = false
	m.until = time.Time{}
	m.saveLocked()
	m.mu.Unlock()
	err := m.send("off")
	m.op.Unlock()
	m.changed()
	if err == nil {
		m.say(false)
	}
	return err
}

// MakeVisible makes the speaker visible for VisibleFor, turning it on if off.
func (m *Manager) MakeVisible() error {
	m.op.Lock()
	m.mu.Lock()
	was := m.on
	m.on = true
	m.until = m.now().Add(VisibleFor)
	if !was {
		m.saveLocked()
	}
	cmd := m.modeLocked()
	m.mu.Unlock()
	err := m.send(cmd)
	m.op.Unlock()
	m.changed()
	if err == nil && !was {
		m.say(true)
	}
	return err
}

// SetName renames the speaker. The name is kept even when the helper fails: it
// is sent again once the helper is back.
func (m *Manager) SetName(name string) error {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return fmt.Errorf("имя не может быть пустым")
	case len(name) > maxName:
		return fmt.Errorf("имя слишком длинное")
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		return fmt.Errorf("в имени недопустимые символы")
	}
	m.op.Lock()
	m.mu.Lock()
	m.name = name
	m.saveLocked()
	m.mu.Unlock()
	err := m.send("name " + name)
	m.op.Unlock()
	m.changed()
	return err
}

// Forget removes the pairing with addr.
func (m *Manager) Forget(addr string) error {
	addr = strings.ToUpper(strings.TrimSpace(addr))
	if !addrRE.MatchString(addr) {
		return fmt.Errorf("нет такого устройства")
	}
	m.op.Lock()
	err := m.send("forget " + addr)
	var cbs []func()
	if err == nil {
		cbs = m.resync()
	}
	m.op.Unlock()
	m.run(cbs)
	m.changed()
	return err
}

// State is a copy of the state.
func (m *Manager) State() State {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	s := State{On: m.on, Name: m.name, Err: m.err, Devices: append([]Device{}, m.devices...)}
	if !m.until.IsZero() && now.Before(m.until) {
		s.Visible, s.VisibleUntil = true, m.until
	}
	return s
}

// Playing says which device plays, if one does.
func (m *Manager) Playing() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.playingLocked()
	return a, a != ""
}

func (m *Manager) playingLocked() string {
	for _, d := range m.devices {
		if d.Playing {
			return d.Addr
		}
	}
	return ""
}

// Event takes one line from the event app.
func (m *Manager) Event(e Event) {
	switch e.E {
	case "hello":
		m.op.Lock()
		cbs := m.resync()
		m.op.Unlock()
		m.run(cbs)
		m.changed()
	case "a2dp":
		m.a2dp(e)
	case "play":
		m.play(e)
	case "volume":
		if e.V < 0 {
			return
		}
		if m.OnVolume != nil {
			m.OnVolume((min(e.V, 127)*100 + 63) / 127)
		}
	case "pair":
		m.op.Lock()
		m.mu.Lock()
		visible := !m.until.IsZero() && m.now().Before(m.until)
		m.mu.Unlock()
		if visible && e.Addr != "" {
			m.send("confirm " + strings.ToUpper(e.Addr))
		}
		m.op.Unlock()
	}
}

func (m *Manager) a2dp(e Event) {
	up := e.State == "connected"
	if !up && e.State != "disconnected" {
		return
	}
	m.op.Lock()
	m.mu.Lock()
	d := m.deviceLocked(e.Addr, up)
	var cmds []string
	var cbs []func()
	fresh := false
	if d != nil {
		if e.Name != "" {
			d.Name = e.Name
		}
		if d.Connected != up {
			fresh = up
			d.Connected = up
			shot := "disconnect"
			if up {
				shot = "connect"
			}
			cbs = append(cbs, func() { m.led(shot) })
		}
		if !up && d.Playing {
			d.Playing = false
			addr := d.Addr
			cbs = append(cbs, func() { m.playing(addr, false) })
		}
	}
	if up {
		cmds = m.connectedLocked(fresh)
	}
	m.mu.Unlock()
	m.send(cmds...)
	m.op.Unlock()
	m.run(cbs)
	m.changed()
}

// connectedLocked is what a device reported connected asks of the adapter:
// nothing may stay connected while off, and a new connection (fresh: it was not
// connected before) ends visibility. A device already connected and reported
// again does not: the speaker stays visible for a second one.
func (m *Manager) connectedLocked(fresh bool) []string {
	if !m.on {
		return []string{"off"}
	}
	if fresh && !m.until.IsZero() {
		m.until = time.Time{}
		return []string{m.modeLocked()}
	}
	return nil
}

func (m *Manager) play(e Event) {
	m.mu.Lock()
	d := m.deviceLocked(e.Addr, e.Playing)
	changed := d != nil && d.Playing != e.Playing
	if changed {
		d.Playing = e.Playing
		d.Connected = d.Connected || e.Playing
	}
	m.mu.Unlock()
	if changed {
		m.playing(strings.ToUpper(e.Addr), e.Playing)
		m.changed()
	}
}

// deviceLocked finds addr; add makes one when there is none.
func (m *Manager) deviceLocked(addr string, add bool) *Device {
	addr = strings.ToUpper(addr)
	if addr == "" {
		return nil
	}
	for i := range m.devices {
		if m.devices[i].Addr == addr {
			return &m.devices[i]
		}
	}
	if !add {
		return nil
	}
	m.devices = append(m.devices, Device{Addr: addr})
	return &m.devices[len(m.devices)-1]
}

// resync takes the devices from the helper's list. A device still connected
// keeps Playing (the app's snapshot that follows a hello sets it); any other
// loses it. Called with op held; returns the callbacks to run.
func (m *Manager) resync() []func() {
	r, err := m.do("list")
	if err != nil {
		return nil
	}
	m.mu.Lock()
	old := m.devices
	devices := make([]Device, 0, len(r.Devices))
	var cbs []func()
	anyUp, fresh := false, false
	for _, d := range r.Devices {
		d.Addr = strings.ToUpper(d.Addr)
		d.Playing = false
		was := false
		for _, o := range old {
			if o.Addr == d.Addr {
				d.Playing = o.Playing && d.Connected
				was = o.Connected
			}
		}
		fresh = fresh || d.Connected && !was
		anyUp = anyUp || d.Connected
		devices = append(devices, d)
	}
	for _, o := range old {
		if !o.Playing {
			continue
		}
		still := false
		for _, d := range devices {
			still = still || d.Addr == o.Addr && d.Playing
		}
		if !still {
			addr := o.Addr
			cbs = append(cbs, func() { m.playing(addr, false) })
		}
	}
	m.devices = devices
	var cmds []string
	if anyUp {
		cmds = m.connectedLocked(fresh)
	}
	m.mu.Unlock()
	m.send(cmds...)
	return cbs
}

// modeLocked is the helper command for the state now.
func (m *Manager) modeLocked() string {
	switch {
	case !m.on:
		return "off"
	case !m.until.IsZero():
		left := m.until.Sub(m.now())
		if left <= 0 {
			return "connectable"
		}
		// Never 0: that means forever on this firmware.
		return fmt.Sprintf("visible %d", max(int((left+time.Second-1)/time.Second), 1))
	default:
		return "connectable"
	}
}

// send runs the commands in order and returns the first failure; every one is
// tried. Called with op held.
func (m *Manager) send(cmds ...string) error {
	var first error
	for _, c := range cmds {
		if _, err := m.do(c); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// do runs one command and keeps its outcome as the state's error.
func (m *Manager) do(cmd string) (Reply, error) {
	r, err := m.ctl.Do(cmd)
	if err != nil {
		log.Printf("bt: %s: %v", verb(cmd), err)
		err = errUnavailable
	} else if !r.OK {
		log.Printf("bt: %s: %s", verb(cmd), r.Error)
		err = fmt.Errorf("Bluetooth: %s", r.Error)
	}
	m.mu.Lock()
	if err != nil {
		m.err = err.Error()
	} else {
		m.err = ""
	}
	m.mu.Unlock()
	return r, err
}

func (m *Manager) run(cbs []func()) {
	for _, f := range cbs {
		f()
	}
}

func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

func (m *Manager) say(on bool) {
	if m.Say != nil {
		m.Say(on)
	}
}

func (m *Manager) playing(addr string, p bool) {
	if m.OnPlaying != nil {
		m.OnPlaying(addr, p)
	}
}

func (m *Manager) led(a string) {
	if m.OnLED != nil {
		m.OnLED(proto.Event{T: "bt", A: a})
	}
}

func (m *Manager) saveLocked() {
	on := m.on
	if err := save(m.path, stored{On: &on, Name: m.name}); err != nil {
		log.Printf("bt: %v", err)
		m.err = err.Error()
	}
}

func load(path string) (stored, error) {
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

// save writes atomically and durably, like alarms.Save.
func save(path string, s stored) error {
	b, err := json.Marshal(s)
	if err != nil {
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
