package airplay

import (
	"context"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"voice/internal/led/proto"
)

type fakeBus struct {
	mu      sync.Mutex
	calls   []busCall
	onEvent func(BusEvent)
	onReady func(BusEvent)
	callErr error
}

type busCall struct {
	iface  string
	method string
	args   []any
}

func (b *fakeBus) Watch(ctx context.Context, onEvent func(BusEvent), onReady func(BusEvent)) error {
	b.mu.Lock()
	b.onEvent = onEvent
	b.onReady = onReady
	b.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func (b *fakeBus) Call(iface, method string, args ...any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.callErr != nil {
		return b.callErr
	}
	b.calls = append(b.calls, busCall{iface: iface, method: method, args: args})
	return nil
}

func (b *fakeBus) emit(ev BusEvent) {
	b.mu.Lock()
	fn := b.onEvent
	b.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

func (b *fakeBus) gotCalls() []busCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]busCall(nil), b.calls...)
}

type fakeRunner struct {
	mu     sync.Mutex
	starts []string
	stops  int
}

func (r *fakeRunner) Start(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starts = append(r.starts, name)
	return nil
}

func (r *fakeRunner) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stops++
	return nil
}

func (r *fakeRunner) snapshot() ([]string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.starts...), r.stops
}

func boolPtr(b bool) *bool        { return &b }
func strPtr(s string) *string     { return &s }
func f64Ptr(v float64) *float64   { return &v }

func TestVolumeConversion(t *testing.T) {
	if got := DBToPercent(-144); got != 0 {
		t.Fatalf("DBToPercent(-144) = %d, want 0", got)
	}
	if got := DBToPercent(-30); got != 0 {
		t.Fatalf("DBToPercent(-30) = %d, want 0", got)
	}
	if got := DBToPercent(-15); got != 50 {
		t.Fatalf("DBToPercent(-15) = %d, want 50", got)
	}
	if got := DBToPercent(0); got != 100 {
		t.Fatalf("DBToPercent(0) = %d, want 100", got)
	}
	if got := PercentToDB(0); got != -144 {
		t.Fatalf("PercentToDB(0) = %v, want -144", got)
	}
	if got := PercentToDB(50); got != -15 {
		t.Fatalf("PercentToDB(50) = %v, want -15", got)
	}
	if got := PercentToDB(100); got != 0 {
		t.Fatalf("PercentToDB(100) = %v, want 0", got)
	}
}

func TestPersistenceTurnOffAndRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "airplay.json")
	bus := &fakeBus{}
	run := &fakeRunner{}
	now := time.Unix(1000, 0)
	m := New(Config{DataPath: path, Bus: bus, Runner: run, Now: func() time.Time { return now }})

	var changes int
	m.OnChange = func() { changes++ }

	st := m.State()
	if !st.On || st.Name != DefaultName {
		t.Fatalf("initial state = %+v", st)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		starts, _ := run.snapshot()
		if len(starts) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	if err := m.SetName("Гостиная"); err != nil {
		t.Fatal(err)
	}
	if err := m.TurnOff(); err != nil {
		t.Fatal(err)
	}
	starts, stops := run.snapshot()
	if !reflect.DeepEqual(starts, []string{DefaultName, "Гостиная"}) || stops < 1 {
		t.Fatalf("starts=%v stops=%d", starts, stops)
	}
	if changes < 2 {
		t.Fatalf("changes=%d, want >= 2", changes)
	}

	// Reload from disk: saved On=false and Name="Гостиная".
	m2 := New(Config{DataPath: path, Bus: bus, Runner: &fakeRunner{}, Now: func() time.Time { return now }})
	st2 := m2.State()
	if st2.On || st2.Name != "Гостиная" {
		t.Fatalf("reloaded state = %+v", st2)
	}
}

func TestActiveGraceEnforcesSpeakerVolumeAndEchoWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "airplay.json")
	bus := &fakeBus{}
	run := &fakeRunner{}
	now := time.Unix(2000, 0)
	var mu sync.Mutex
	curVol := 25
	var gotVols []int
	var leds []proto.Event
	var actives []bool
	var playings []bool

	m := New(Config{DataPath: path, Bus: bus, Runner: run, Now: func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}})
	m.CurrentVolume = func() int {
		mu.Lock()
		defer mu.Unlock()
		return curVol
	}
	m.OnVolume = func(v int) {
		mu.Lock()
		gotVols = append(gotVols, v)
		curVol = v
		mu.Unlock()
	}
	m.OnLED = func(e proto.Event) {
		mu.Lock()
		leds = append(leds, e)
		mu.Unlock()
	}
	m.OnActive = func(a bool) {
		mu.Lock()
		actives = append(actives, a)
		mu.Unlock()
	}
	m.OnPlaying = func(p bool) {
		mu.Lock()
		playings = append(playings, p)
		mu.Unlock()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	for {
		bus.mu.Lock()
		ready := bus.onEvent != nil
		bus.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// Client connects and pushes 80% (-6 dB) within activeGrace: ignored, speaker pushes 25% (-22.5 dB).
	bus.emit(BusEvent{Active: boolPtr(true), VolumeDB: f64Ptr(-6.0), ClientName: strPtr("iPhone")})
	deadline := time.Now().Add(time.Second)
	for len(bus.gotCalls()) < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	if len(gotVols) != 0 || curVol != 25 {
		mu.Unlock()
		t.Fatalf("grace failed: gotVols=%v curVol=%d", gotVols, curVol)
	}
	mu.Unlock()

	calls := bus.gotCalls()
	if calls[0].method != "SetAirplayVolume" || calls[0].args[0].(float64) != PercentToDB(25) {
		t.Fatalf("first call = %+v, want SetAirplayVolume(%v)", calls[0], PercentToDB(25))
	}

	// Echo of 25% (-22.5 dB) within echoWindow does not trigger OnVolume.
	mu.Lock()
	now = now.Add(1 * time.Second)
	mu.Unlock()
	bus.emit(BusEvent{VolumeDB: f64Ptr(-22.5)})
	mu.Lock()
	if len(gotVols) != 0 {
		mu.Unlock()
		t.Fatalf("echo triggered OnVolume: %v", gotVols)
	}
	// Advance past activeGrace (3s) and echoWindow (2s) before real slider movement.
	now = now.Add(3 * time.Second)
	mu.Unlock()

	// Real slider movement to 60% (-12 dB) after grace is adopted.
	bus.emit(BusEvent{VolumeDB: f64Ptr(-12.0)})
	mu.Lock()
	if !reflect.DeepEqual(gotVols, []int{60}) {
		mu.Unlock()
		t.Fatalf("gotVols = %v, want [60]", gotVols)
	}
	mu.Unlock()

	// Speaker knob sets 70%: sends -9 dB and ignores its own echo.
	if err := m.SetVolume(70); err != nil {
		t.Fatal(err)
	}
	bus.emit(BusEvent{VolumeDB: f64Ptr(-9.0)})
	mu.Lock()
	if !reflect.DeepEqual(gotVols, []int{60}) {
		mu.Unlock()
		t.Fatalf("knob echo triggered OnVolume: %v", gotVols)
	}
	mu.Unlock()

	// Disconnect clears state and fires disconnect events.
	if err := m.Disconnect(); err != nil {
		t.Fatal(err)
	}
	bus.emit(BusEvent{Active: boolPtr(false)})
	st := m.State()
	if st.Active || st.Playing || st.Client != "" {
		t.Fatalf("state after disconnect = %+v", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(actives, []bool{true, false}) {
		t.Fatalf("actives = %v, want [true false]", actives)
	}
	if !reflect.DeepEqual(playings, []bool{true, false}) {
		t.Fatalf("playings = %v, want [true false]", playings)
	}
	if len(leds) < 2 || leds[0].A != "connect" || leds[len(leds)-1].A != "disconnect" {
		t.Fatalf("leds = %+v", leds)
	}
}

func TestPlayerStateAndRemoteCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "airplay.json")
	bus := &fakeBus{}
	m := New(Config{DataPath: path, Bus: bus, Runner: &fakeRunner{}})
	var playings []bool
	m.OnPlaying = func(p bool) { playings = append(playings, p) }

	m.handleEvent(BusEvent{Active: boolPtr(true), PlayerState: strPtr("Paused"), Track: strPtr("Artist — Song")})
	if st := m.State(); !st.Active || st.Playing || st.Track != "Artist — Song" {
		t.Fatalf("paused state = %+v", st)
	}
	m.handleEvent(BusEvent{PlayerState: strPtr("Playing")})
	if st := m.State(); !st.Playing {
		t.Fatalf("expected playing=true, got %+v", st)
	}
	m.handleEvent(BusEvent{PlayerState: strPtr("Stopped")})
	if st := m.State(); st.Playing {
		t.Fatalf("expected playing=false, got %+v", st)
	}
	m.handleEvent(BusEvent{PlayerState: strPtr("Not Available")})
	if st := m.State(); !st.Playing {
		t.Fatalf("expected fallback playing=true on Not Available, got %+v", st)
	}
	if !reflect.DeepEqual(playings, []bool{true, false, true}) {
		t.Fatalf("playings = %v, want [true false true]", playings)
	}

	if err := m.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := m.Play(); err != nil {
		t.Fatal(err)
	}
	if err := m.Next(); err != nil {
		t.Fatal(err)
	}
	if err := m.Prev(); err != nil {
		t.Fatal(err)
	}
	calls := bus.gotCalls()
	gotMethods := make([]string, len(calls))
	for i, c := range calls {
		gotMethods[i] = c.method
	}
	wantMethods := []string{"Pause", "Play", "Next", "Previous"}
	if !reflect.DeepEqual(gotMethods, wantMethods) {
		t.Fatalf("remote methods = %v, want %v", gotMethods, wantMethods)
	}
}
