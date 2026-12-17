package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"voice/internal/bt"
	"voice/internal/volume"
)

// fakeSol records the transport commands sent to Soloist.
type fakeSol struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeSol) rec(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return nil
}
func (f *fakeSol) Pause() error { return f.rec("pause") }
func (f *fakeSol) Play() error  { return f.rec("play") }
func (f *fakeSol) Next() error  { return f.rec("next") }
func (f *fakeSol) Prev() error  { return f.rec("prev") }
func (f *fakeSol) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

type srcRig struct {
	s    *sources
	sol  *fakeSol
	mu   sync.Mutex
	keys []int
	pb   []string
}

func newSrcRig() *srcRig {
	r := &srcRig{sol: &fakeSol{}}
	r.s = &sources{
		sol: r.sol,
		keys: func(code int) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.keys = append(r.keys, code)
			return nil
		},
		onPlayback: func(status string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.pb = append(r.pb, status)
		},
	}
	return r
}

// settle waits for the commands sources sends in the background.
func (r *srcRig) settle(t *testing.T) {
	t.Helper()
	for range 400 {
		if r.s.idle() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("background commands did not finish")
}

func (r *srcRig) gotKeys() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.keys...)
}

func (r *srcRig) lastPlayback() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pb) == 0 {
		return ""
	}
	return r.pb[len(r.pb)-1]
}

func TestPhoneStartPausesSoloist(t *testing.T) {
	r := newSrcRig()
	r.s.Soloist("playing")
	r.s.Phone(true)
	r.settle(t)
	if got := r.sol.got(); !reflect.DeepEqual(got, []string{"pause"}) {
		t.Fatalf("soloist got %v, want [pause]", got)
	}
	if got := r.lastPlayback(); got != "playing" {
		t.Errorf("playback %q, want playing", got)
	}
	// Soloist reports the pause; the phone still plays.
	r.s.Soloist("paused")
	r.settle(t)
	if got := r.lastPlayback(); got != "playing" {
		t.Errorf("after Soloist paused: playback %q, want playing", got)
	}
	if got := r.gotKeys(); len(got) != 0 {
		t.Errorf("keys %v sent to the phone", got)
	}
	// Repeated reports do not pause Soloist again.
	r.s.Phone(true)
	r.settle(t)
	if got := r.sol.got(); len(got) != 1 {
		t.Errorf("soloist got %v, want one pause", got)
	}
}

func TestSoloistStartPausesPhone(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Soloist("playing")
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause}) {
		t.Fatalf("keys %v, want [127]", got)
	}
	if got := r.sol.got(); len(got) != 0 {
		t.Errorf("soloist got %v", got)
	}
	// Buffering (a track change) is no new start.
	r.s.Soloist("buffering")
	r.s.Soloist("playing")
	r.settle(t)
	if got := r.gotKeys(); len(got) != 1 {
		t.Errorf("keys %v, want one pause", got)
	}
}

func TestCommandsGoToLastSource(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	if err := r.s.Next(); err != nil {
		t.Fatal(err)
	}
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyNext}) {
		t.Fatalf("keys %v, want [87]", got)
	}
	r.s.Phone(false)
	r.s.Soloist("playing")
	r.settle(t)
	if err := r.s.Next(); err != nil {
		t.Fatal(err)
	}
	if got := r.sol.got(); !reflect.DeepEqual(got, []string{"next"}) {
		t.Fatalf("soloist got %v, want [next]", got)
	}
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyNext}) {
		t.Errorf("keys %v, want only the first next", got)
	}
}

// A phone that stopped (but is still connected) stays the current source
// until Spotify plays.
func TestPausedPhoneStaysCurrent(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Phone(false)
	for _, c := range []struct {
		do  func() error
		key int
	}{{r.s.Play, keyPlay}, {r.s.Pause, keyPause}, {r.s.Prev, keyPrev}} {
		if err := c.do(); err != nil {
			t.Fatal(err)
		}
		if got := r.gotKeys(); got[len(got)-1] != c.key {
			t.Fatalf("keys %v, want %d last", got, c.key)
		}
	}
	if got := r.sol.got(); len(got) != 0 {
		t.Fatalf("soloist got %v while the phone is the last source", got)
	}
	r.s.Soloist("playing")
	r.s.Soloist("paused")
	r.settle(t)
	n := len(r.gotKeys())
	if err := r.s.Play(); err != nil {
		t.Fatal(err)
	}
	if got := r.sol.got(); !reflect.DeepEqual(got, []string{"play"}) {
		t.Errorf("soloist got %v, want [play]", got)
	}
	if got := r.gotKeys(); len(got) != n {
		t.Errorf("keys %v after Soloist played", got)
	}
}

func TestNoPhoneCommandsGoToSoloist(t *testing.T) {
	r := newSrcRig()
	r.s.Play()
	r.s.Pause()
	r.s.Next()
	r.s.Prev()
	if got := r.sol.got(); !reflect.DeepEqual(got, []string{"play", "pause", "next", "prev"}) {
		t.Errorf("soloist got %v", got)
	}
	if got := r.gotKeys(); len(got) != 0 {
		t.Errorf("keys %v", got)
	}
}

func TestDuckPausesAndResumesPhone(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Duck(0.2) // ducking again changes nothing
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause}) {
		t.Fatalf("keys %v, want [127]", got)
	}
	r.s.Phone(false) // the phone reports our pause
	r.s.Duck(1)
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause, keyPlay}) {
		t.Fatalf("keys %v, want [127 126]", got)
	}
	r.s.Duck(1)
	r.settle(t)
	if got := r.gotKeys(); len(got) != 2 {
		t.Errorf("keys %v: second Duck(1) sent something", got)
	}

	// The user paused the phone: the assistant must not start it.
	r = newSrcRig()
	r.s.Phone(true)
	r.s.Phone(false)
	r.s.Duck(0.2)
	r.s.Duck(1)
	r.settle(t)
	if got := r.gotKeys(); len(got) != 0 {
		t.Errorf("keys %v for a phone paused by the user", got)
	}
	// Nor does Soloist ducking touch Soloist.
	if got := r.sol.got(); len(got) != 0 {
		t.Errorf("soloist got %v", got)
	}
}

// Spotify started while the phone was ducked (a voice request): the phone stays paused.
func TestDuckNoResumeAfterSoloistStarts(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false)
	r.s.Soloist("playing")
	r.s.Duck(1)
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause}) {
		t.Errorf("keys %v, want only [127]", got)
	}
}

func TestCombinedPlayback(t *testing.T) {
	r := newSrcRig()
	steps := []struct {
		do      func()
		want    string
		playing bool
	}{
		{func() { r.s.Soloist("paused") }, "paused", false},
		{func() { r.s.Soloist("playing") }, "playing", true},
		{func() { r.s.Phone(true) }, "playing", true},
		{func() { r.s.Soloist("paused") }, "playing", true},
		{func() { r.s.Phone(false) }, "paused", false},
		{func() { r.s.Soloist("stopped") }, "stopped", false}, // Soloist is the last to report
		{func() { r.s.Phone(true) }, "playing", true},
		{func() { r.s.Phone(false) }, "paused", false},
	}
	for i, st := range steps {
		st.do()
		if got := r.lastPlayback(); got != st.want {
			t.Errorf("step %d: playback %q, want %q", i, got, st.want)
		}
		if got := r.s.Playing(); got != st.playing {
			t.Errorf("step %d: Playing() = %v", i, got)
		}
	}
	r.settle(t)
}

// Without Bluetooth the daemon sees exactly Soloist's statuses, buffering
// left out as before (the daemon ignored it).
func TestSoloistOnlyPlaybackPassesThrough(t *testing.T) {
	r := newSrcRig()
	for _, s := range []string{"playing", "buffering", "playing", "paused", "stopped", ""} {
		r.s.Soloist(s)
	}
	r.mu.Lock()
	got := fmt.Sprint(r.pb)
	r.mu.Unlock()
	if got != "[playing playing paused stopped]" {
		t.Errorf("playback %s", got)
	}
}

// The calls come from Soloist's, Bluetooth's and the daemon's goroutines; this
// test is for -race.
func TestSourcesConcurrent(t *testing.T) {
	r := newSrcRig()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				switch (i + j) % 6 {
				case 0:
					r.s.Phone(j%2 == 0)
				case 1:
					r.s.Soloist("playing")
				case 2:
					r.s.Soloist("paused")
				case 3:
					r.s.Next()
				case 4:
					r.s.Duck(0.2)
				default:
					r.s.Duck(1)
					r.s.Playing()
				}
			}
		}()
	}
	wg.Wait()
	r.settle(t)
}

func TestConnectPhone(t *testing.T) {
	connectPhone(nil, nil, nil, nil) // no Bluetooth: nothing to do
	r := newSrcRig()
	f := &recSetter{}
	vol := volume.New(f, filepath.Join(t.TempDir(), "volume"))
	bm := bt.New(filepath.Join(t.TempDir(), "bt.json"), nil, time.Now)
	connectPhone(bm, r.s, vol, nil)
	bm.OnPlaying("AA:BB", true)
	if !r.s.Playing() || r.s.current() != fromPhone {
		t.Error("the phone's playback did not reach sources")
	}
	bm.OnVolume(64)
	if got := vol.Volume(); got != 64 || !reflect.DeepEqual(f.sets, []int{64}) {
		t.Errorf("volume %d, sets %v", got, f.sets)
	}
	r.settle(t)
}

type recSetter struct{ sets []int }

func (r *recSetter) SetVolume(v int) error { r.sets = append(r.sets, v); return nil }

// Ducked Spotify plays on; a phone paused for the assistant must look the same
// to the daemon, or it takes the pause for the user undoing a command.
func TestDuckedPhoneStillPlaysForTheDaemon(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false) // our pause
	if got := r.lastPlayback(); got != "playing" {
		t.Errorf("playback %q while ducked", got)
	}
	if r.s.Playing() {
		t.Error("Playing() while the phone is paused")
	}
	r.s.Duck(1)
	r.s.Phone(true)
	r.s.Phone(false) // the user's pause
	if got := r.lastPlayback(); got != "paused" {
		t.Errorf("playback %q after the user paused", got)
	}
	r.settle(t)
}

// A voice «пауза» during an assistant turn over phone music must hold: the
// end of the turn does not start the phone again.
func TestPauseDuringDuckHolds(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false)
	if err := r.s.Pause(); err != nil {
		t.Fatal(err)
	}
	r.s.Duck(1) // the turn ends, or Hush (it ducks to 1 the same way)
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause, keyPause}) {
		t.Errorf("keys %v, want [127 127]: no 126 after the user's pause", got)
	}
	if got := r.lastPlayback(); got != "paused" {
		t.Errorf("playback %q after the user's pause", got)
	}
	// Next during the turn also ends our pause: no 126 after it.
	r = newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false)
	r.s.Next()
	r.s.Duck(1)
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause, keyNext}) {
		t.Errorf("keys %v, want [127 87]", got)
	}
}

// An alarm during an assistant turn over phone music: Hush resumes the phone
// in the background, and the ring must see it as playing and pause it after.
func TestPendingResumeCountsAsPlaying(t *testing.T) {
	r := newSrcRig()
	gate := make(chan struct{})
	inner := r.s.keys
	r.s.keys = func(code int) error {
		err := inner(code) // recorded on entry
		if code == keyPlay {
			<-gate
		}
		return err
	}
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false)
	r.s.Duck(1) // 126 queued and held at the gate
	if !r.s.Playing() {
		t.Fatal("Playing() false with a resume on its way")
	}
	if got := r.lastPlayback(); got != "playing" {
		t.Errorf("playback %q", got)
	}
	done := make(chan error)
	go func() { done <- r.s.Pause() }()
	time.Sleep(30 * time.Millisecond)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause, keyPlay}) {
		t.Fatalf("keys %v before the 126 finished: the pause overtook it", got)
	}
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause, keyPlay, keyPause}) {
		t.Errorf("keys %v, want [127 126 127]", got)
	}
	if r.s.Playing() {
		t.Error("still playing after the pause")
	}
	r.settle(t)
}

// Commands still return the source's error.
func TestCommandErrors(t *testing.T) {
	r := newSrcRig()
	r.s.keys = func(int) error { return fmt.Errorf("no input") }
	r.s.Phone(true)
	if err := r.s.Next(); err == nil {
		t.Error("no error from the phone")
	}
	r.settle(t)
}

// A pending resume the phone never answers runs out.
func TestPendingResumeRunsOut(t *testing.T) {
	defer func(d time.Duration) { resumeWait = d }(resumeWait)
	resumeWait = 20 * time.Millisecond
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2)
	r.s.Phone(false)
	r.s.Duck(1)
	time.Sleep(60 * time.Millisecond)
	if r.s.Playing() {
		t.Error("still playing")
	}
	if got := r.lastPlayback(); got != "paused" {
		t.Errorf("playback %q", got)
	}
	r.settle(t)
}

func TestPhoneGoneBackToSoloist(t *testing.T) {
	r := newSrcRig()
	r.s.Phone(true)
	r.s.Duck(0.2) // ducked when it went away
	r.s.PhoneGone()
	if got := r.lastPlayback(); got != "paused" {
		t.Errorf("playback %q after the phone went away", got)
	}
	r.s.Duck(1)
	r.s.Next()
	r.settle(t)
	if got := r.gotKeys(); !reflect.DeepEqual(got, []int{keyPause}) {
		t.Errorf("keys %v, want only the duck's 127", got)
	}
	if got := r.sol.got(); !reflect.DeepEqual(got, []string{"next"}) {
		t.Errorf("soloist got %v, want [next]", got)
	}
}

type nopCtl struct{}

func (nopCtl) Do(string) (bt.Reply, error) { return bt.Reply{}, nil }

// The Manager's disconnect reaches sources through connectPhone, and the
// panel's OnChange still runs.
func TestConnectPhoneDisconnect(t *testing.T) {
	r := newSrcRig()
	vol := volume.New(&recSetter{}, filepath.Join(t.TempDir(), "volume"))
	bm := bt.New(filepath.Join(t.TempDir(), "bt.json"), nopCtl{}, time.Now)
	var changes int
	connectPhone(bm, r.s, vol, func() { changes++ })
	bm.Event(bt.Event{E: "a2dp", Addr: "AA:BB:CC:DD:EE:FF", Name: "Pixel 8", State: "connected"})
	bm.OnPlaying("AA:BB:CC:DD:EE:FF", true)
	if r.s.current() != fromPhone {
		t.Fatal("phone not current")
	}
	bm.Event(bt.Event{E: "a2dp", Addr: "AA:BB:CC:DD:EE:FF", State: "disconnected"})
	if r.s.current() != fromSoloist {
		t.Error("commands still go to a phone that went away")
	}
	if r.s.Playing() || r.lastPlayback() == "playing" {
		t.Errorf("playing after the disconnect: %q", r.lastPlayback())
	}
	if changes == 0 {
		t.Error("the panel's OnChange was not called")
	}
	r.settle(t)
}

type keyCtl struct {
	cmds  []string
	reply bt.Reply
	err   error
}

func (k *keyCtl) Do(cmd string) (bt.Reply, error) {
	k.cmds = append(k.cmds, cmd)
	return k.reply, k.err
}

func TestHelperKeys(t *testing.T) {
	c := &keyCtl{reply: bt.Reply{OK: true}}
	keys := helperKeys(c)
	if err := keys(127); err != nil {
		t.Fatal(err)
	}
	if len(c.cmds) != 1 || c.cmds[0] != "key 127" {
		t.Fatalf("sent %q, want [key 127]", c.cmds)
	}
	c.reply = bt.Reply{Error: "boom"}
	if err := keys(87); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("ok:false gave %v", err)
	}
	c.err = errors.New("down")
	if err := keys(87); err == nil {
		t.Fatal("helper error not returned")
	}
}

type fakeAir struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeAir) rec(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return nil
}
func (f *fakeAir) Pause() error      { return f.rec("pause") }
func (f *fakeAir) Play() error       { return f.rec("play") }
func (f *fakeAir) Next() error       { return f.rec("next") }
func (f *fakeAir) Prev() error       { return f.rec("prev") }
func (f *fakeAir) Disconnect() error { return f.rec("disconnect") }
func (f *fakeAir) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestSourcesThreeWaySwitching(t *testing.T) {
	r := newSrcRig()
	air := &fakeAir{}
	r.s.air = air

	r.s.Soloist("playing")
	r.s.Phone(true)
	r.settle(t)
	if !reflect.DeepEqual(r.sol.got(), []string{"pause"}) {
		t.Fatalf("soloist = %v, want [pause]", r.sol.got())
	}
	r.s.Soloist("paused")

	// AirPlay starts: pauses phone (Spotify already paused).
	r.s.AirPlay(true)
	r.settle(t)
	if r.s.current() != fromAirPlay || !r.s.Playing() {
		t.Fatalf("current=%v playing=%v", r.s.current(), r.s.Playing())
	}
	if !reflect.DeepEqual(r.gotKeys(), []int{keyPause}) {
		t.Fatalf("phone keys = %v, want [127]", r.gotKeys())
	}

	// Transport commands route to AirPlay.
	if err := r.s.Next(); err != nil {
		t.Fatal(err)
	}
	if err := r.s.Pause(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(air.got(), []string{"next", "pause"}) {
		t.Fatalf("airplay calls = %v, want [next pause]", air.got())
	}

	// Soloist takes over: drops AirPlay session and switches routing back.
	r.s.Soloist("playing")
	r.settle(t)
	if r.s.current() != fromSoloist {
		t.Fatalf("current = %v, want fromSoloist", r.s.current())
	}
	if got := air.got(); len(got) != 3 || got[2] != "disconnect" {
		t.Fatalf("airplay calls = %v, want trailing disconnect", got)
	}
}

func TestSourcesAirPlayTakeoverByPhoneAndGone(t *testing.T) {
	r := newSrcRig()
	air := &fakeAir{}
	r.s.air = air

	r.s.AirPlay(true)
	r.s.Duck(0.2) // AirPlay uses gain ducking, not Pause
	r.settle(t)
	if len(air.got()) != 0 {
		t.Fatalf("duck sent commands to AirPlay: %v", air.got())
	}

	// Phone starts: drops AirPlay session.
	r.s.Phone(true)
	r.settle(t)
	if !reflect.DeepEqual(air.got(), []string{"disconnect"}) || r.s.current() != fromPhone {
		t.Fatalf("air=%v current=%v", air.got(), r.s.current())
	}

	// Phone stops, AirPlay plays then disconnects: routing returns to Spotify.
	r.s.Phone(false)
	r.s.AirPlay(true)
	r.s.AirPlayGone()
	r.settle(t)
	if r.s.current() != fromSoloist || r.s.Playing() {
		t.Fatalf("after AirPlayGone: current=%v playing=%v", r.s.current(), r.s.Playing())
	}
}
