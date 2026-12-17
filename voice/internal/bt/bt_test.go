package bt

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"voice/internal/led/proto"
)

// fakeCtl records commands and answers them like BtCtl.
type fakeCtl struct {
	mu      sync.Mutex
	cmds    []string
	list    Reply // the answer to "list"
	fail    error // every command fails with it while set
	restart func()
}

func (f *fakeCtl) Do(cmd string) (Reply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	if f.fail != nil {
		return Reply{}, f.fail
	}
	if cmd == "list" {
		r := f.list
		r.OK = true
		return r, nil
	}
	return Reply{OK: true}, nil
}

func (f *fakeCtl) OnRestart(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restart = fn
}

// take returns the commands sent since the last take.
func (f *fakeCtl) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cmds
	f.cmds = nil
	return c
}

type rig struct {
	t       *testing.T
	m       *Manager
	c       *fakeCtl
	path    string
	now     time.Time
	mu      sync.Mutex
	says    []bool
	playing []string
	volumes []int
	leds    []proto.Event
	changes int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := &rig{t: t, c: &fakeCtl{}, path: filepath.Join(t.TempDir(), "bluetooth.json"),
		now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
	return g.start()
}

func (g *rig) start() *rig {
	g.m = New(g.path, g.c, func() time.Time { return g.now })
	g.m.Say = func(on bool) { g.mu.Lock(); g.says = append(g.says, on); g.mu.Unlock() }
	g.m.OnPlaying = func(addr string, p bool) {
		g.mu.Lock()
		g.playing = append(g.playing, fmt.Sprintf("%s %v", addr, p))
		g.mu.Unlock()
	}
	g.m.OnVolume = func(v int) { g.mu.Lock(); g.volumes = append(g.volumes, v); g.mu.Unlock() }
	g.m.OnLED = func(e proto.Event) { g.mu.Lock(); g.leds = append(g.leds, e); g.mu.Unlock() }
	g.m.OnChange = func() { g.mu.Lock(); g.changes++; g.mu.Unlock() }
	return g
}

// restore runs Run's startup part: a cancelled context returns right after it.
func (g *rig) restore() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g.m.Run(ctx)
}

func (g *rig) wantCmds(want ...string) {
	g.t.Helper()
	if got := g.c.take(); !slices.Equal(got, want) {
		g.t.Fatalf("commands %q, want %q", got, want)
	}
}

func (g *rig) advance(d time.Duration) {
	g.now = g.now.Add(d)
	g.m.tick()
}

func (g *rig) file() map[string]any {
	g.t.Helper()
	b, err := os.ReadFile(g.path)
	if err != nil {
		g.t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		g.t.Fatal(err)
	}
	return v
}

const phone = "AA:BB:CC:DD:EE:FF"

func connected(addr string) Event {
	return Event{E: "a2dp", Addr: addr, Name: "Pixel 8", State: "connected"}
}
func disconnected(addr string) Event {
	return Event{E: "a2dp", Addr: addr, Name: "Pixel 8", State: "disconnected"}
}

func TestTurnOnVisibleSendsNameAndVisible(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.c.take()
	if err := g.m.TurnOn(true); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("name LibreStation", "visible 300")
	s := g.m.State()
	if !s.On || !s.Visible || !s.VisibleUntil.Equal(g.now.Add(VisibleFor)) || s.Name != DefaultName {
		t.Errorf("state %+v", s)
	}
	if f := g.file(); f["on"] != true || f["name"] != DefaultName {
		t.Errorf("file %v", f)
	}
	if !slices.Equal(g.says, []bool{true}) {
		t.Errorf("says %v", g.says)
	}
}

func TestVisibleEndsAfterFiveMinutes(t *testing.T) {
	g := newRig(t)
	g.m.TurnOn(true)
	g.c.take()
	g.advance(VisibleFor - time.Second)
	g.wantCmds()
	if !g.m.State().Visible {
		t.Fatal("visibility ended early")
	}
	g.advance(time.Second)
	g.wantCmds("connectable")
	if s := g.m.State(); s.Visible || !s.VisibleUntil.IsZero() || !s.On {
		t.Errorf("state %+v", s)
	}
	g.advance(time.Second)
	g.wantCmds()
}

func TestVisibleEndsOnFirstConnect(t *testing.T) {
	g := newRig(t)
	g.m.TurnOn(true)
	g.c.take()
	g.m.Event(connected(phone))
	g.wantCmds("connectable")
	if g.m.State().Visible {
		t.Error("still visible")
	}
	g.advance(VisibleFor)
	g.wantCmds()
}

func TestMakeVisible(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.c.take()
	if err := g.m.MakeVisible(); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("visible 300")
	if len(g.says) != 0 {
		t.Errorf("says %v while already on", g.says)
	}
	g.m.TurnOff()
	g.c.take()
	g.says = nil
	g.m.MakeVisible()
	g.wantCmds("visible 300")
	if !g.m.State().On || !slices.Equal(g.says, []bool{true}) {
		t.Errorf("state %+v says %v", g.m.State(), g.says)
	}
}

func TestTurnOffClearsVisibility(t *testing.T) {
	g := newRig(t)
	g.m.TurnOn(true)
	g.c.take()
	if err := g.m.TurnOff(); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("off")
	if s := g.m.State(); s.On || s.Visible {
		t.Errorf("state %+v", s)
	}
	if f := g.file(); f["on"] != false {
		t.Errorf("file %v", f)
	}
	if !slices.Equal(g.says, []bool{true, false}) {
		t.Errorf("says %v", g.says)
	}
	g.advance(VisibleFor)
	g.wantCmds()
	g.m.Event(connected(phone))
	g.wantCmds("off")
}

func TestRunRestoresSavedState(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		on         bool
		mode       string
	}{
		{"off", `{"on":false}`, false, "off"},
		{"on", `{"on":true}`, true, "connectable"},
		{"missing", "", true, "connectable"},
		{"named", `{"on":true,"name":"Кухня"}`, true, "connectable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t)
			if tc.file != "" {
				os.WriteFile(g.path, []byte(tc.file), 0o644)
				g.start()
			}
			g.restore()
			name := DefaultName
			if tc.name == "named" {
				name = "Кухня"
			}
			g.wantCmds("name "+name, tc.mode, "list")
			if s := g.m.State(); s.On != tc.on || s.Visible || s.Name != name {
				t.Errorf("state %+v", s)
			}
			if len(g.says) != 0 {
				t.Errorf("says %v at startup", g.says)
			}
		})
	}
}

func TestBrokenFileKeptAsBad(t *testing.T) {
	g := newRig(t)
	os.WriteFile(g.path, []byte("{"), 0o644)
	g.start()
	if s := g.m.State(); !s.On || s.Err == "" {
		t.Errorf("state %+v", s)
	}
	if _, err := os.Stat(g.path + ".bad"); err != nil {
		t.Error(err)
	}
}

func TestPlayEventsReachOnPlaying(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	if a, ok := g.m.Playing(); !ok || a != phone {
		t.Errorf("Playing() = %q %v", a, ok)
	}
	g.m.Event(Event{E: "play", Addr: phone, Playing: true}) // no change, no call
	g.m.Event(Event{E: "play", Addr: phone, Playing: false})
	if _, ok := g.m.Playing(); ok {
		t.Error("still playing")
	}
	if want := []string{phone + " true", phone + " false"}; !slices.Equal(g.playing, want) {
		t.Errorf("OnPlaying %q, want %q", g.playing, want)
	}
	d := g.m.State().Devices
	if len(d) != 1 || d[0].Addr != phone || d[0].Name != "Pixel 8" || !d[0].Connected || d[0].Playing {
		t.Errorf("devices %+v", d)
	}
}

func TestDisconnectWhilePlayingStopsPlaying(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	g.m.Event(disconnected(phone))
	if want := []string{phone + " true", phone + " false"}; !slices.Equal(g.playing, want) {
		t.Errorf("OnPlaying %q, want %q", g.playing, want)
	}
	if _, ok := g.m.Playing(); ok {
		t.Error("still playing")
	}
	if d := g.m.State().Devices; len(d) != 1 || d[0].Connected || d[0].Playing {
		t.Errorf("devices %+v", d)
	}
}

func TestVolumeEventScales(t *testing.T) {
	g := newRig(t)
	for _, v := range []int{127, 64, 0, -1, 200} {
		g.m.Event(Event{E: "volume", V: v})
	}
	if want := []int{100, 50, 0, 100}; !slices.Equal(g.volumes, want) {
		t.Errorf("volumes %v, want %v", g.volumes, want)
	}
}

func TestHelloResyncsFromList(t *testing.T) {
	g := newRig(t)
	g.restore()
	other := "11:22:33:44:55:66"
	gone := "99:88:77:66:55:44"
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	g.m.Event(connected(gone))
	g.m.Event(Event{E: "play", Addr: gone, Playing: true})
	g.c.take()
	g.playing = nil
	g.c.list = Reply{Devices: []Device{
		{Addr: phone, Name: "Pixel 8", Connected: true},
		{Addr: other, Name: "iPad"},
	}}
	g.m.Event(Event{E: "hello"})
	g.wantCmds("list")
	d := g.m.State().Devices
	if len(d) != 2 || d[0].Addr != phone || !d[0].Connected || d[1].Addr != other || d[1].Connected || d[1].Name != "iPad" {
		t.Fatalf("devices %+v", d)
	}
	// The phone still connected keeps playing until the snapshot says otherwise.
	if !d[0].Playing {
		t.Error("hello cleared Playing of a connected device")
	}
	if want := []string{gone + " false"}; !slices.Equal(g.playing, want) {
		t.Errorf("OnPlaying %q, want %q", g.playing, want)
	}
	// The snapshot replays the connection: no new connect shot for it.
	g.leds = nil
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: false})
	if len(g.leds) != 0 {
		t.Errorf("leds %+v", g.leds)
	}
	if _, ok := g.m.Playing(); ok {
		t.Error("still playing after snapshot")
	}
}

func TestHelloFailureKeepsDevices(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.Event(connected(phone))
	g.c.fail = fmt.Errorf("broken pipe")
	g.m.Event(Event{E: "hello"})
	s := g.m.State()
	if len(s.Devices) != 1 || s.Err != "Bluetooth недоступен" {
		t.Errorf("state %+v", s)
	}
}

func TestPairConfirmedOnlyWhileVisible(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.c.take()
	g.m.Event(Event{E: "pair", Addr: phone, Variant: 2})
	g.wantCmds()
	g.m.MakeVisible()
	g.c.take()
	g.m.Event(Event{E: "pair", Addr: phone, Variant: 2})
	g.wantCmds("confirm " + phone)
	g.advance(VisibleFor)
	g.c.take()
	g.m.Event(Event{E: "pair", Addr: phone, Variant: 2})
	g.wantCmds()
}

func TestSetName(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.c.take()
	if err := g.m.SetName("  Кухня "); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("name Кухня")
	if g.m.State().Name != "Кухня" || g.file()["name"] != "Кухня" {
		t.Errorf("state %+v file %v", g.m.State(), g.file())
	}
	for _, bad := range []string{"", "   ", "a\nvisible 0", strings.Repeat("я", 125)} {
		if err := g.m.SetName(bad); err == nil {
			t.Errorf("SetName(%q) accepted", bad)
		}
	}
	g.wantCmds()
}

func TestForget(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	g.c.take()
	g.c.list = Reply{}
	if err := g.m.Forget(strings.ToLower(phone)); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("forget "+phone, "list")
	if d := g.m.State().Devices; len(d) != 0 {
		t.Errorf("devices %+v", d)
	}
	if _, ok := g.m.Playing(); ok {
		t.Error("forgotten device still playing")
	}
	if err := g.m.Forget("visible 0"); err == nil {
		t.Error("bad address accepted")
	}
	g.wantCmds()
}

func TestCtlErrorsReachState(t *testing.T) {
	g := newRig(t)
	g.c.fail = fmt.Errorf("helper gone")
	if err := g.m.TurnOn(true); err == nil || err.Error() != "Bluetooth недоступен" {
		t.Errorf("err %v", err)
	}
	if len(g.says) != 0 {
		t.Errorf("says %v after a failure", g.says)
	}
	if s := g.m.State(); s.Err != "Bluetooth недоступен" || !s.On {
		t.Errorf("state %+v", s)
	}
	g.c.fail = nil
	g.m.TurnOn(false)
	if s := g.m.State(); s.Err != "" {
		t.Errorf("error stayed: %+v", s)
	}
}

func TestRestartReappliesState(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.TurnOn(true)
	g.advance(time.Minute)
	g.c.take()
	g.c.restart()
	g.wantCmds("name LibreStation", "visible 240", "list")
	g.m.TurnOff()
	g.c.take()
	g.c.restart()
	g.wantCmds("name LibreStation", "off", "list")
	if len(g.says) != 2 {
		t.Errorf("says %v", g.says)
	}
}

func TestLEDEvents(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.advance(time.Second)
	if len(g.leds) != 0 {
		t.Fatalf("leds %+v while not visible", g.leds)
	}
	g.m.TurnOn(true)
	g.advance(time.Second)
	g.advance(time.Second)
	visible := proto.Event{T: "bt", A: "visible"}
	if want := []proto.Event{visible, visible}; !ledsEqual(g.leds, want) {
		t.Fatalf("leds %+v, want %+v", g.leds, want)
	}
	g.leds = nil
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	g.advance(time.Second)
	g.m.Event(disconnected(phone))
	g.advance(time.Second)
	want := []proto.Event{{T: "bt", A: "connect"}, {T: "bt", A: "playing"}, {T: "bt", A: "disconnect"}}
	if !ledsEqual(g.leds, want) {
		t.Errorf("leds %+v, want %+v", g.leds, want)
	}
	// Playing wins over visible.
	g.leds = nil
	g.m.MakeVisible()
	g.m.Event(Event{E: "play", Addr: phone, Playing: true})
	g.advance(time.Second)
	if want := []proto.Event{{T: "bt", A: "playing"}}; !ledsEqual(g.leds, want) {
		t.Errorf("leds %+v, want %+v", g.leds, want)
	}
}

func ledsEqual(a, b []proto.Event) bool {
	return slices.EqualFunc(a, b, func(x, y proto.Event) bool { return x.T == y.T && x.A == y.A })
}

func TestRunReturnsOnCancel(t *testing.T) {
	g := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.m.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
}

// TestHelperProcess is the fake btctl.sh the helper tests start. It logs every
// line to BT_FAKE_LOG, answers with CRLF, exits on "crash" and hangs on "hang".
func TestHelperProcess(t *testing.T) {
	log := os.Getenv("BT_FAKE_LOG")
	if log == "" {
		return
	}
	f, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		os.Exit(2)
	}
	fmt.Fprintln(f, "start")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		line := in.Text()
		fmt.Fprintln(f, line)
		switch {
		case line == "":
			continue
		case line == "crash":
			os.Exit(3)
		case line == "hang":
			select {}
		case line == "list":
			fmt.Print(`{"ok":true,"devices":[{"addr":"AA:BB:CC:DD:EE:FF","name":"Pixel 8","connected":true}],"scan":21,"name":"LibreStation"}` + "\r\n")
		case line == "bad":
			fmt.Print(`{"ok":false,"error":"call returned false"}` + "\r\n")
		default:
			fmt.Print(`{"ok":true}` + "\r\n")
		}
	}
	os.Exit(0)
}

func fakeHelper(t *testing.T) (*Helper, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("BT_FAKE_LOG", log)
	oldB, oldT := helperBackoff, helperTimeout
	helperBackoff, helperTimeout = 300*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { helperBackoff, helperTimeout = oldB, oldT })
	h := NewHelper([]string{os.Args[0], "-test.run=^TestHelperProcess$"})
	t.Cleanup(h.Close)
	return h, log
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return strings.Fields(strings.ReplaceAll(string(b), " ", "_"))
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestHelperDo(t *testing.T) {
	if helperTimeout != 5*time.Second || helperBackoff != time.Second {
		t.Errorf("timeout %v backoff %v", helperTimeout, helperBackoff)
	}
	h, _ := fakeHelper(t)
	r, err := h.Do("list")
	if err != nil || !r.OK || r.Scan != 21 || r.Name != "LibreStation" || len(r.Devices) != 1 || !r.Devices[0].Connected {
		t.Errorf("list: %+v %v", r, err)
	}
	r, err = h.Do("bad")
	if err != nil || r.OK || r.Error != "call returned false" {
		t.Errorf("bad: %+v %v", r, err)
	}
	if _, err := h.Do("name a\nvisible 0"); err == nil {
		t.Error("command with a newline accepted")
	}
}

func TestHelperTimeout(t *testing.T) {
	h, log := fakeHelper(t)
	start := time.Now()
	if _, err := h.Do("hang"); err == nil {
		t.Error("hang answered")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("timeout took %v", d)
	}
	// The hung process is replaced; the next one answers.
	waitFor(t, "restart", func() bool { return strings.Count(strings.Join(logLines(t, log), " "), "start") == 2 })
	if r, err := h.Do("connectable"); err != nil || !r.OK {
		t.Errorf("after restart: %+v %v", r, err)
	}
}

func TestHelperRestartReappliesState(t *testing.T) {
	h, log := fakeHelper(t)
	g := &rig{t: t, path: filepath.Join(t.TempDir(), "bluetooth.json"),
		now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
	g.m = New(g.path, h, func() time.Time { return g.now })
	g.restore()
	if err := g.m.TurnOn(true); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := h.Do("crash"); err == nil {
		t.Error("crash answered")
	}
	// While the helper is down, commands fail fast rather than hang.
	if err := g.m.SetName("Кухня"); err == nil {
		t.Error("SetName succeeded with the helper down")
	}
	if d := time.Since(start); d > helperTimeout {
		t.Errorf("failure took %v", d)
	}
	waitFor(t, "state re-applied", func() bool {
		l := logLines(t, log)
		i := slices.Index(l, "crash")
		return i >= 0 && slices.Contains(l[i:], "start") &&
			slices.Contains(l[i:], "name_Кухня") && slices.Contains(l[i:], "visible_300")
	})
}

// Only a new connection ends visibility: an already connected phone reported
// again (hello, snapshot, helper restart) leaves the speaker visible for a second
// device.
func TestVisibleSurvivesReportsOfAConnectedDevice(t *testing.T) {
	g := newRig(t)
	g.c.list = Reply{Devices: []Device{{Addr: phone, Name: "Pixel 8", Connected: true}}}
	g.restore()
	g.m.Event(connected(phone))
	g.m.MakeVisible()
	g.c.take()

	g.m.Event(Event{E: "hello"})
	g.m.Event(connected(phone))
	g.m.Event(Event{E: "play", Addr: phone})
	g.wantCmds("list")
	if !g.m.State().Visible {
		t.Fatal("hello and snapshot ended visibility")
	}

	g.advance(time.Minute)
	g.c.take()
	g.c.restart()
	g.wantCmds("name LibreStation", "visible 240", "list")
	if !g.m.State().Visible {
		t.Fatal("helper restart ended visibility")
	}

	g.c.list.Devices = append(g.c.list.Devices, Device{Addr: "11:22:33:44:55:66", Name: "iPad"})
	if err := g.m.Forget("99:88:77:66:55:44"); err != nil {
		t.Fatal(err)
	}
	g.wantCmds("forget 99:88:77:66:55:44", "list")
	if !g.m.State().Visible {
		t.Fatal("Forget ended visibility")
	}

	g.m.Event(connected("11:22:33:44:55:66"))
	g.wantCmds("connectable")
	if g.m.State().Visible {
		t.Error("a new connection did not end visibility")
	}
}

// A connection that only the list shows (its event lost while the app was away)
// still ends visibility.
func TestResyncNewConnectionEndsVisibility(t *testing.T) {
	g := newRig(t)
	g.restore()
	g.m.MakeVisible()
	g.c.take()
	g.c.list = Reply{Devices: []Device{{Addr: phone, Name: "Pixel 8", Connected: true}}}
	g.m.Event(Event{E: "hello"})
	g.wantCmds("list", "connectable")
	if g.m.State().Visible {
		t.Error("still visible")
	}
}
