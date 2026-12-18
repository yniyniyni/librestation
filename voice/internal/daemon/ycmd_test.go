package daemon

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"voice/internal/bt"
	miccap "voice/internal/capture"
	"voice/internal/wav"
	"voice/internal/ycmd"
)

// cmdTest is a daemon with a fake assistant (idle), music playing and a
// settable clock; voiced started an hour ago. Word "x" pauses.
func cmdTest(t *testing.T) (*Daemon, *fakeAct, *fakeAssistant, *time.Time, chan struct{}) {
	t.Helper()
	f := &fakeAct{}
	d, done := newTest(t, f, "pause", false)
	a := &fakeAssistant{}
	d.opt.Assistant = a
	clock := time.Unix(100000, 0)
	d.now = func() time.Time { return clock }
	d.started = clock.Add(-time.Hour)
	d.ObservePlayback("playing")
	return d, f, a, &clock, done
}

func say(d *Daemon, cmd string) {
	d.mu.Lock()
	d.onCommand(cmd, 0.9)
	d.mu.Unlock()
}

// lastHit is the newest hit; it fails the test when there is none.
func lastHit(t *testing.T, d *Daemon) Hit {
	t.Helper()
	hits := d.state().Hits
	if len(hits) == 0 {
		t.Fatal("no hit recorded")
	}
	return hits[0]
}

// idle waits a moment and checks that nothing was run.
func idle(t *testing.T, f *fakeAct, a *fakeAssistant) {
	t.Helper()
	time.Sleep(50 * time.Millisecond)
	if g := f.got(); len(g) != 0 || a.hushed() != 0 {
		t.Fatalf("actuator %v, hushes %d", g, a.hushed())
	}
}

func TestCommandWhileListeningIgnored(t *testing.T) {
	for _, st := range []string{"listening", "thinking", "followup"} {
		t.Run(st, func(t *testing.T) {
			d, f, a, _, _ := cmdTest(t)
			a.setState(st)
			say(d, "стоп")
			idle(t, f, a)
			if h := lastHit(t, d); h.Fired || !h.Debounced || h.Source != "yandex" {
				t.Fatalf("hit %+v", h)
			}
		})
	}
}

func TestStopWhileSpeakingHushes(t *testing.T) {
	d, f, a, _, done := cmdTest(t)
	a.mu.Lock()
	a.state = "speaking"
	a.mu.Unlock()
	d.yring.write(make([]int16, 16000))
	say(d, "хватит")
	<-done
	if a.hushed() != 1 || len(f.got()) != 0 {
		t.Fatalf("hushes %d, actuator %v", a.hushed(), f.got())
	}
	h := lastHit(t, d)
	if !h.Fired || h.Action != "hush" || h.Word != "хватит" || h.Name != "хватит" || h.Source != "yandex" {
		t.Fatalf("hit %+v", h)
	}
	d.mu.Lock()
	n := len(d.hits[0].audio)
	d.mu.Unlock()
	if n != 16000 {
		t.Fatalf("clip %d samples", n)
	}
}

// The barge-in cuts the reply 150 ms into «стоп», before the model hears it:
// the word still hushes, and a later one is a request again.
func TestStopRightAfterBargeInHushes(t *testing.T) {
	d, f, a, clock, done := cmdTest(t)
	a.setState("listening")
	a.mu.Lock()
	a.spoke = clock.Add(-hushGrace)
	a.mu.Unlock()
	say(d, "стоп")
	<-done
	if a.hushed() != 1 || len(f.got()) != 0 {
		t.Fatalf("hushes %d, actuator %v", a.hushed(), f.got())
	}
	if h := lastHit(t, d); !h.Fired || h.Action != "hush" {
		t.Fatalf("hit %+v", h)
	}

	d, f, a, clock, _ = cmdTest(t)
	a.setState("listening")
	a.mu.Lock()
	a.spoke = clock.Add(-hushGrace - time.Millisecond)
	a.mu.Unlock()
	say(d, "стоп")
	idle(t, f, a)
	if h := lastHit(t, d); h.Fired || !h.Debounced {
		t.Fatalf("late stop: hit %+v", h)
	}
}

func TestNextWhileSpeakingIgnored(t *testing.T) {
	d, f, a, _, _ := cmdTest(t)
	a.mu.Lock()
	a.state = "speaking"
	a.mu.Unlock()
	say(d, "дальше")
	idle(t, f, a)
	if h := lastHit(t, d); h.Fired || !h.Debounced {
		t.Fatalf("hit %+v", h)
	}
}

// Volume commands work with nothing playing: the ring shows the new level.
func TestVolumeCommandsWithoutMusic(t *testing.T) {
	for _, c := range []struct{ cmd, want string }{{"громче", "louder"}, {"тише", "quieter"}} {
		t.Run(c.cmd, func(t *testing.T) {
			d, f, _, _, done := cmdTest(t)
			d.playback = "paused"
			say(d, c.cmd)
			<-done
			if g := f.got(); !slices.Equal(g, []string{c.want}) {
				t.Fatalf("actuator %v", g)
			}
			if h := lastHit(t, d); !h.Fired || h.Playback {
				t.Fatalf("hit %+v", h)
			}
		})
	}
}

func TestPlayingActions(t *testing.T) {
	for _, c := range []struct{ cmd, want string }{
		{"стоп", "pause"}, {"хватит", "pause"}, {"пауза", "pause"},
		{"дальше", "next"}, {"следующий", "next"}, {"назад", "prev"},
		{"громче", "louder"}, {"тише", "quieter"}, {"продолжи", ""}, {"играй", ""},
	} {
		t.Run(c.cmd, func(t *testing.T) {
			d, f, a, _, done := cmdTest(t)
			say(d, c.cmd)
			h := lastHit(t, d)
			if c.want == "" {
				idle(t, f, a)
				if h.Fired || !h.Debounced {
					t.Fatalf("hit %+v", h)
				}
				return
			}
			<-done
			if g := f.got(); !slices.Equal(g, []string{c.want}) {
				t.Fatalf("actuator %v", g)
			}
			if !h.Fired || h.Debounced || h.Action != c.want || !h.Playback {
				t.Fatalf("hit %+v", h)
			}
		})
	}
	d, f, a, _, _ := cmdTest(t)
	say(d, "включи свет")
	say(d, "домой")
	idle(t, f, a)
	if n := len(d.state().Hits); n != 0 {
		t.Fatalf("%d hits for unused commands", n)
	}
}

func TestContinueWindow(t *testing.T) {
	d, f, _, clock, done := cmdTest(t)
	d.ObservePlayback("paused")
	*clock = clock.Add(12 * time.Minute)
	say(d, "дальше") // not playing: only "продолжи" acts
	if h := lastHit(t, d); h.Fired || h.Debounced {
		t.Fatalf("next while paused: %+v", h)
	}
	say(d, "продолжи")
	<-done
	if g := f.got(); !slices.Equal(g, []string{"play"}) {
		t.Fatalf("12 min: actuator %v", g)
	}
	*clock = clock.Add(4 * time.Minute) // 16 min since it played
	say(d, "продолжи")
	time.Sleep(50 * time.Millisecond)
	if g := f.got(); len(g) != 1 {
		t.Fatalf("16 min: actuator %v", g)
	}
	if h := lastHit(t, d); h.Fired {
		t.Fatalf("16 min: hit %+v", h)
	}

	// A long play counts until it stops.
	d.ObservePlayback("playing")
	*clock = clock.Add(time.Hour)
	d.ObservePlayback("paused")
	*clock = clock.Add(5 * time.Minute)
	say(d, "продолжи")
	<-done
	if g := f.got(); len(g) != 2 {
		t.Fatalf("after a long play: actuator %v", g)
	}

	// Never played, voiced started 5 minutes ago.
	d2, f2, _, clock2, done2 := cmdTest(t)
	d2.ObservePlayback("paused")
	d2.lastPlaying = time.Time{}
	d2.started = clock2.Add(-5 * time.Minute)
	say(d2, "продолжи")
	<-done2
	if g := f2.got(); !slices.Equal(g, []string{"play"}) {
		t.Fatalf("after start: actuator %v", g)
	}
}

func TestQuickOffAndGroupOff(t *testing.T) {
	d, f, a, _, done := cmdTest(t)
	d.settings.Quick.Off = true
	say(d, "стоп")
	idle(t, f, a)
	if n := len(d.state().Hits); n != 0 {
		t.Fatalf("off: %d hits", n)
	}
	d.settings.Quick = QuickSettings{Disabled: map[string]bool{"volume": true}}
	say(d, "громче")
	idle(t, f, a)
	if n := len(d.state().Hits); n != 0 {
		t.Fatalf("volume off: %d hits", n)
	}
	say(d, "стоп")
	<-done
	if g := f.got(); !slices.Equal(g, []string{"pause"}) {
		t.Fatalf("actuator %v", g)
	}
}

func TestDryRun(t *testing.T) {
	d, f, a, _, _ := cmdTest(t)
	d.settings.DryRun = true
	say(d, "стоп")
	a.mu.Lock()
	a.state = "speaking"
	a.mu.Unlock()
	say(d, "стоп")
	idle(t, f, a)
	hits := d.state().Hits
	if len(hits) != 2 || hits[0].Fired || hits[1].Fired {
		t.Fatalf("hits %+v", hits)
	}
}

func TestYandexFalseNoWordDir(t *testing.T) {
	d, _, _, _, done := cmdTest(t)
	d.yring.write(make([]int16, 16000))
	words := func() []string {
		e, _ := os.ReadDir(filepath.Join(d.opt.DataDir, "words"))
		var n []string
		for _, x := range e {
			n = append(n, x.Name())
		}
		return n
	}
	before, falses := words(), d.newFalses("x")
	say(d, "стоп")
	<-done
	d.mu.Lock()
	h := d.hits[len(d.hits)-1]
	d.mu.Unlock()
	if err := d.setVerdict(h, "false"); err != nil {
		t.Fatal(err)
	}
	d.waitIO()
	if got := lastHit(t, d); got.Verdict != "false" || got.FalseFile != "" {
		t.Fatalf("hit %+v", got)
	}
	if after := words(); !slices.Equal(after, before) {
		t.Fatalf("words %v, was %v", after, before)
	}
	if n := d.newFalses("x"); n != falses {
		t.Fatalf("newFalses %d, was %d", n, falses)
	}
	if n := d.newFalses("стоп"); n != 0 {
		t.Fatalf("newFalses(стоп) %d", n)
	}
}

func TestNoModel(t *testing.T) {
	d, err := New(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d.spotCommands(make([]int16, miccap.BlockFrames*miccap.Channels))
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { d.Run(ctx); close(stopped) }()
	cancel()
	<-stopped
	if n := len(d.state().Hits); n != 0 {
		t.Fatalf("%d hits", n)
	}
}

func TestDebounceShared(t *testing.T) {
	d, f, a, clock, done := cmdTest(t)
	fireWord(d, "x") // our word, action pause
	<-done
	*clock = clock.Add(100 * time.Millisecond)
	say(d, "стоп")
	time.Sleep(50 * time.Millisecond)
	if g := f.got(); len(g) != 1 || a.hushed() != 0 {
		t.Fatalf("actuator %v", g)
	}
	if h := lastHit(t, d); h.Fired || !h.Debounced {
		t.Fatalf("hit %+v", h)
	}
}

// TestYandexClipLevel: the clip ring keeps channel 0 at its own level (the
// spotter gets it x1/64), so panel playback and the judge hear it.
func TestYandexClipLevel(t *testing.T) {
	d := stockDaemon(t, t.TempDir(), true)
	d.spot = nopSpotter{}
	const blocks = 10
	for b := 0; b < blocks; b++ {
		blk := make([]int16, miccap.BlockFrames*miccap.Channels)
		for i := 0; i < miccap.BlockFrames; i++ {
			n := b*miccap.BlockFrames + i
			blk[i*miccap.Channels] = int16(8000 * math.Sin(2*math.Pi*300*float64(n)/miccap.Rate))
		}
		d.spotCommands(blk)
	}
	d.mu.Lock()
	clip := d.yring.last(blocks * miccap.BlockFrames / 3 / 2) // second half: past filter warm-up
	d.mu.Unlock()
	var ss float64
	for _, v := range clip {
		ss += float64(v) * float64(v)
	}
	// A sine of amplitude 8000 has RMS 5657.
	if rms := math.Sqrt(ss / float64(len(clip))); rms < 5000 || rms > 6300 {
		t.Fatalf("clip RMS %.0f, want ~5657 (channel 0 at x1)", rms)
	}
}

// nopSpotter hears nothing.
type nopSpotter struct{}

func (nopSpotter) Push([]float32, func(string, float64)) {}

func TestMissingStockCommands(t *testing.T) {
	m := &ycmd.Model{}
	for _, n := range stockCommandNames {
		if n != "назад" && n != "тише" {
			m.Commands = append(m.Commands, ycmd.Command{Name: n})
		}
	}
	m.Commands = append(m.Commands, ycmd.Command{Name: "алиса"})
	if g := MissingStockCommands(m); !slices.Equal(g, []string{"назад", "тише"}) {
		t.Fatalf("missing %v", g)
	}
}

// TestRealSpotCommands drives the real model through the daemon: raw
// capture blocks of the recordings, playback "playing", the clock advanced
// with the audio so debounce sees real time.
func TestRealSpotCommands(t *testing.T) {
	dir, clips := os.Getenv("YCMD_DIR"), os.Getenv("YCMD_CLIPS")
	if dir == "" || clips == "" {
		t.Skip("YCMD_DIR or YCMD_CLIPS not set")
	}
	m, err := ycmd.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		clip string
		want []string
	}{
		// стоп пауза продолжи дальше назад громче тише хватит следующий;
		// "продолжи" while playing does nothing.
		{"music", []string{"pause", "pause", "next", "prev", "louder", "quieter", "pause", "next"}},
		{"talk", nil},
	} {
		t.Run(c.clip, func(t *testing.T) {
			ch0, err := wav.ReadFile(filepath.Join(clips, c.clip+".wav"), miccap.Rate) // channel 0
			if err != nil {
				t.Fatal(err)
			}
			f := &fakeAct{}
			d, err := New(Options{DataDir: t.TempDir(), Actuator: f, Commands: m})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.waitIO)
			var ms atomic.Int64 // audio time
			base := time.Unix(100000, 0)
			d.now = func() time.Time { return base.Add(time.Duration(ms.Load()) * time.Millisecond) }
			d.started = base.Add(-time.Hour)
			d.ObservePlayback("playing")
			blk := make([]int16, miccap.BlockFrames*miccap.Channels)
			for p := 0; p+miccap.BlockFrames <= len(ch0); p += miccap.BlockFrames {
				for i, v := range ch0[p : p+miccap.BlockFrames] {
					blk[i*miccap.Channels] = v
				}
				d.spotCommands(blk)
				ms.Add(1000 * miccap.BlockFrames / miccap.Rate)
			}
			for deadline := time.Now().Add(2 * time.Second); len(f.got()) < len(c.want) && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			if g := f.got(); !slices.Equal(g, c.want) {
				t.Fatalf("actuator %v, want %v", g, c.want)
			}
			for _, h := range d.state().Hits {
				if h.Source != "yandex" {
					t.Fatalf("hit %+v", h)
				}
			}
		})
	}
}

// recSpotter keeps what it was given.
type recSpotter struct{ got [][]float32 }

func (r *recSpotter) Push(pcm []float32, _ func(string, float64)) {
	r.got = append(r.got, append([]float32(nil), pcm...))
}

// TestChannel0Shared: with the Yandex model and the assistant both present
// (the production setup), one channel-0 computation per block feeds both:
// the spotter at InputGain as before, the clip ring at x1, and the assistant
// at x1 times LiveGain.
func TestChannel0Shared(t *testing.T) {
	d, a := newAsst(t, &fakeAct{}, "")
	rec := &recSpotter{}
	d.spot, d.yin = rec, ycmd.NewInput()
	ref := ycmd.NewInput() // the same input on its own, for the expected values
	const blocks = 10
	var want []float32
	for b := 0; b < blocks; b++ {
		blk := make([]int16, miccap.BlockFrames*miccap.Channels)
		for i := 0; i < miccap.BlockFrames; i++ {
			n := b*miccap.BlockFrames + i
			blk[i*miccap.Channels] = int16(8000 * math.Sin(2*math.Pi*300*float64(n)/miccap.Rate))
		}
		d.spotCommands(blk)
		want = ref.Process(blk)
	}
	if len(rec.got) != blocks || len(a.live) != blocks {
		t.Fatalf("spotter %d blocks, assistant %d, want %d each", len(rec.got), len(a.live), blocks)
	}
	got, live := rec.got[blocks-1], a.live[blocks-1]
	d.mu.Lock()
	clip := d.yring.last(len(got))
	d.mu.Unlock()
	if len(live) != len(got) || len(clip) != len(got) {
		t.Fatalf("lengths spotter %d, assistant %d, clip %d", len(got), len(live), len(clip))
	}
	for i, v := range got {
		if v != want[i] {
			t.Fatalf("spotter sample %d = %v, want %v (unchanged)", i, v, want[i])
		}
		x1 := float64(v) / ycmd.InputGain
		if math.Abs(float64(clip[i])-x1) > 1 {
			t.Fatalf("clip sample %d = %d, want %.0f (x1)", i, clip[i], x1)
		}
		if math.Abs(float64(live[i])-x1*LiveGain) > 1 {
			t.Fatalf("assistant sample %d = %d, want %.0f (x1 x LiveGain)", i, live[i], x1*LiveGain)
		}
	}
}

// fakeWakeSpot fires whenever it is pushed to, as far as fires says.
type fakeWakeSpot struct {
	pushes, fires int
}

func (f *fakeWakeSpot) Push(_ []float32, fire func(string, float64)) {
	f.pushes++
	if f.fires > 0 {
		f.fires--
		fire("алиса", 0.9)
	}
}

func TestStockWakeCallsTheAssistant(t *testing.T) {
	d, _, a, clock, _ := cmdTest(t)
	d.mu.Lock()
	d.onStockWake("alisa", "Алиса", 0.9)
	d.mu.Unlock()
	wakes := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.wakes
	}
	if wakes() != 1 {
		t.Fatalf("%d wakes", wakes())
	}
	h := lastHit(t, d)
	if h.Word != "alisa" || h.Name != "Алиса" || h.Source != "yandex" || h.Action != "assistant" || !h.Fired {
		t.Fatalf("hit %+v", h)
	}
	d.mu.Lock()
	d.onStockWake("alisa", "Алиса", 0.9) // the same word, once more
	d.mu.Unlock()
	if wakes() != 1 {
		t.Errorf("a repeat woke it: %d", wakes())
	}
	*clock = clock.Add(wakeRepeat)
	a.mu.Lock()
	a.state = "speaking"
	a.mu.Unlock()
	d.mu.Lock()
	d.onStockWake("alisa", "Алиса", 0.9) // the reply's echo
	d.mu.Unlock()
	if wakes() != 1 {
		t.Errorf("woken while speaking: %d", wakes())
	}
}

func TestStockWakeOffCostsNothing(t *testing.T) {
	f := &fakeWakeSpot{}
	resets := 0
	w := &wakeSpot{id: "alisa", name: "Алиса", spot: f, reset: func() { resets++ }}
	pcm := make([]float32, 10)
	w.push(pcm, func(float64) { t.Fatal("fired while off") })
	if f.pushes != 0 {
		t.Fatalf("%d pushes while off", f.pushes)
	}
	w.on = true
	f.fires = 1
	fired := 0
	w.push(pcm, func(float64) { fired++ })
	w.push(pcm, func(float64) { fired++ })
	if f.pushes != 2 || fired != 1 || resets != 1 {
		t.Errorf("pushes %d, fired %d, resets %d", f.pushes, fired, resets)
	}
}

func TestWakeWordsNameTheStockOnes(t *testing.T) {
	d, _, _, _, _ := cmdTest(t)
	d.opt.Wake = []WakeModel{{ID: "alisa", Name: "Алиса"}, {ID: "yandex", Name: "Яндекс"}}
	d.settings.StockWake = map[string]bool{"yandex": true}
	if g := d.WakeWords(); !slices.Contains(g, "Яндекс") || slices.Contains(g, "Алиса") {
		t.Errorf("words %v", g)
	}
}

// Our words listen to channel 0 at its own level, as the commands do.
func TestSpotCommandsReturnsChannelZero(t *testing.T) {
	d, _, _, _, _ := cmdTest(t)
	block := make([]int16, miccap.BlockFrames*miccap.Channels)
	for i := range miccap.BlockFrames {
		block[i*miccap.Channels] = int16(8000 * math.Sin(2*math.Pi*300*float64(i)/miccap.Rate))
		block[i*miccap.Channels+3] = 30000 // a microphone: not this
	}
	var clip []int16
	for range 20 {
		clip = d.spotCommands(block)
	}
	if len(clip) != miccap.BlockFrames/3 {
		t.Fatalf("%d samples", len(clip))
	}
	peak := 0
	for _, v := range clip {
		peak = max(peak, int(v), -int(v))
	}
	if peak < 4000 || peak > 12000 {
		t.Errorf("peak %d, want about 8000: channel 0 at its own level", peak)
	}
}

type fakeBT struct {
	mu    sync.Mutex
	calls []string
	st    bt.State
}

func (b *fakeBT) rec(s string) error {
	b.mu.Lock()
	b.calls = append(b.calls, s)
	b.mu.Unlock()
	return nil
}
func (b *fakeBT) TurnOn(visible bool) error { return b.rec(fmt.Sprintf("on(%v)", visible)) }
func (b *fakeBT) TurnOff() error            { return b.rec("off") }
func (b *fakeBT) MakeVisible() error        { return b.rec("visible") }
func (b *fakeBT) SetName(n string) error    { return b.rec("name(" + n + ")") }
func (b *fakeBT) Forget(a string) error     { return b.rec("forget(" + a + ")") }
func (b *fakeBT) State() bt.State           { return b.st }
func (b *fakeBT) got() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

func TestBluetoothCommandsRunWhenIdle(t *testing.T) {
	for _, c := range []struct{ cmd, want string }{{"включи блютуз", "on(true)"}, {"выключи блютуз", "off"}} {
		t.Run(c.cmd, func(t *testing.T) {
			d, _, _, _, done := cmdTest(t)
			b := &fakeBT{}
			d.opt.Bluetooth = b
			d.playback = "paused" // works with or without music
			say(d, c.cmd)
			<-done
			if g := b.got(); !slices.Equal(g, []string{c.want}) {
				t.Fatalf("bluetooth %v", g)
			}
			if h := lastHit(t, d); !h.Fired {
				t.Fatalf("hit %+v", h)
			}
		})
	}
}

func TestBluetoothCommandsIgnoredInSession(t *testing.T) {
	for _, st := range []string{"listening", "thinking", "speaking", "followup"} {
		d, f, a, _, _ := cmdTest(t)
		b := &fakeBT{}
		d.opt.Bluetooth = b
		a.mu.Lock()
		a.state = st
		a.mu.Unlock()
		say(d, "включи блютуз")
		idle(t, f, a)
		if g := b.got(); len(g) != 0 {
			t.Fatalf("%s: bluetooth %v", st, g)
		}
	}
}

func TestBluetoothGroupSwitch(t *testing.T) {
	d, f, a, _, _ := cmdTest(t)
	b := &fakeBT{}
	d.opt.Bluetooth = b
	d.settings.Quick = QuickSettings{Disabled: map[string]bool{"bluetooth": true}}
	say(d, "включи блютуз")
	idle(t, f, a)
	if g := b.got(); len(g) != 0 {
		t.Fatalf("bluetooth %v", g)
	}
}

func TestBluetoothDuringRing(t *testing.T) {
	d, f, a, _, _ := cmdTest(t)
	b := &fakeBT{}
	d.opt.Bluetooth = b
	d.opt.Ring = &fakeRing{on: true}
	say(d, "включи блютуз")
	idle(t, f, a)
	if g := b.got(); len(g) != 0 {
		t.Fatalf("bluetooth %v", g)
	}
}

func TestBluetoothNilDoesNothing(t *testing.T) {
	d, _, _, _, done := cmdTest(t)
	say(d, "включи блютуз")
	say(d, "выключи блютуз")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("action never finished")
	}
}

func TestBluetoothGroupListed(t *testing.T) {
	found := false
	for _, g := range quickGroups {
		found = found || g.id == "bluetooth"
	}
	if !found {
		t.Fatal("no bluetooth group")
	}
	if !slices.Contains(stockCommandNames, "включи блютуз") || !slices.Contains(stockCommandNames, "выключи блютуз") {
		t.Fatal("stock names")
	}
}

func TestPlayCommandAnytime(t *testing.T) {
	// Works long after playback stopped and long after startup.
	d, f, _, clock, done := cmdTest(t)
	d.ObservePlayback("paused")
	*clock = clock.Add(time.Hour)
	say(d, "играй")
	<-done
	if g := f.got(); !slices.Equal(g, []string{"play"}) {
		t.Fatalf("after 1h pause: actuator %v", g)
	}
	if h := lastHit(t, d); !h.Fired || h.Action != "play" {
		t.Fatalf("hit %+v", h)
	}

	// Works when nothing has ever played and voiced started long ago.
	d2, f2, _, _, done2 := cmdTest(t)
	d2.ObservePlayback("paused")
	d2.lastPlaying = time.Time{}
	say(d2, "играй")
	<-done2
	if g := f2.got(); !slices.Equal(g, []string{"play"}) {
		t.Fatalf("never played: actuator %v", g)
	}

	// Respects Quick.Off and Quick.Disabled["play"].
	d3, f3, a3, _, _ := cmdTest(t)
	d3.ObservePlayback("paused")
	d3.settings.Quick.Off = true
	say(d3, "играй")
	d3.settings.Quick = QuickSettings{Disabled: map[string]bool{"play": true}}
	say(d3, "играй")
	idle(t, f3, a3)

	// Debounced during assistant sessions.
	for _, st := range []string{"listening", "speaking"} {
		d4, f4, a4, _, _ := cmdTest(t)
		d4.ObservePlayback("paused")
		a4.setState(st)
		say(d4, "играй")
		idle(t, f4, a4)
		if h := lastHit(t, d4); h.Fired || !h.Debounced {
			t.Fatalf("%s: hit %+v", st, h)
		}
	}

	// Debounced and does not stop a ringing alarm/timer.
	d5, f5, a5, _, _ := cmdTest(t)
	d5.ObservePlayback("paused")
	r := &fakeRing{on: true}
	d5.opt.Ring = r
	say(d5, "играй")
	idle(t, f5, a5)
	if r.stops != 0 {
		t.Fatalf("ring stops = %d, want 0", r.stops)
	}
	if h := lastHit(t, d5); h.Fired || !h.Debounced {
		t.Fatalf("during ring: hit %+v", h)
	}

	if !stockCommandName("играй") {
		t.Fatal(`stockCommandName("играй") = false`)
	}
}
