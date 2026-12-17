package scene

import (
	"testing"
	"time"

	"voice/internal/led/anim"
	"voice/internal/led/asset"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{time.Date(2026, 1, 1, 12, 34, 0, 0, time.UTC)} }
func lit(r anim.Ring) bool {
	for _, c := range r {
		if c != (asset.RGB{}) {
			return true
		}
	}
	return false
}

func flat(g uint8) *asset.Anim {
	f := make([]uint8, asset.ScreenW*asset.ScreenH)
	for i := range f {
		f[i] = g
	}
	return &asset.Anim{Frames: [][]uint8{f}, Delays: []time.Duration{time.Second}}
}

func newScene(a Assets) (*Scene, *clock) {
	c := newClock()
	return New(a, c.now), c
}

func TestIdleShowsClock(t *testing.T) {
	s, c := newScene(Assets{})
	scr, ring := s.Frame()
	if want := anim.Clock(asset.BuiltinFont(), c.now(), 3); scr != want {
		t.Fatal("idle screen is not the clock")
	}
	if lit(ring) {
		t.Fatal("ring must be dark on clock")
	}
}

func TestPlayingShowsSpectrumPausedShowsClock(t *testing.T) {
	s, c := newScene(Assets{})
	var bands [12]float64
	for i := range bands {
		bands[i] = 1
	}
	s.Audio(0.5, bands)
	s.Playing(true)
	scr, ring := s.Frame()
	var peaks [12]float64
	if want := anim.Spectrum(bands, &peaks, 40*time.Millisecond); scr != want {
		t.Fatal("playing screen is not spectrum")
	}
	if lit(ring) {
		t.Fatal("ring must be dark on music")
	}
	s.Playing(false)
	c.add(40 * time.Millisecond)
	scr, _ = s.Frame()
	if scr != anim.Clock(asset.BuiltinFont(), c.now(), 3) {
		t.Fatal("paused must show clock")
	}
}

func TestMusicStyles(t *testing.T) {
	s, c := newScene(Assets{})
	var bands [12]float64
	bands[0] = 0.8
	s.Audio(0, bands)
	s.Playing(true)
	st := DefaultSettings()
	st.Music = "clockbar"
	s.SetSettings(st)
	scr, _ := s.Frame()
	if scr != anim.ClockBar(asset.BuiltinFont(), c.now(), bands) {
		t.Fatal("clockbar mismatch")
	}
	st.Music = "scope"
	s.SetSettings(st)
	scr, _ = s.Frame()
	if scr != anim.Scope(bands, 0) {
		t.Fatal("scope mismatch")
	}
}

func TestVolumeOverlayExpires(t *testing.T) {
	s, c := newScene(Assets{})
	s.Volume(50, 1)
	_, ring := s.Frame()
	if ring != anim.VolumeRing(50) {
		t.Fatal("volume ring expected")
	}
	c.add(1400 * time.Millisecond)
	if _, ring = s.Frame(); ring != anim.VolumeRing(50) {
		t.Fatal("still expected at 1.4s")
	}
	c.add(200 * time.Millisecond)
	if _, ring = s.Frame(); lit(ring) {
		t.Fatal("overlay must be gone at 1.6s")
	}
}

func TestFastKnobLatestWins(t *testing.T) {
	s, c := newScene(Assets{})
	for v := 1; v <= 20; v++ {
		s.Volume(v, 1)
		c.add(40 * time.Millisecond)
	}
	if _, ring := s.Frame(); ring != anim.VolumeRing(20) {
		t.Fatal("latest volume must win")
	}
}

func TestVolumeTimerRestarts(t *testing.T) {
	s, c := newScene(Assets{})
	s.Volume(30, 1)
	c.add(1 * time.Second)
	s.Volume(31, 1)
	c.add(1 * time.Second)
	if _, ring := s.Frame(); ring != anim.VolumeRing(31) {
		t.Fatal("expiry must count from the last Volume")
	}
}

func TestVolumePulseAssetByDirection(t *testing.T) {
	up, down := flat(10), flat(200)
	var pu, pd [11]*asset.Anim
	pu[5], pd[5] = up, down
	s, c := newScene(Assets{Pulse: map[string][11]*asset.Anim{"up": pu, "down": pd}})
	s.Volume(50, 1)
	scr, _ := s.Frame()
	if scr != anim.VolumePulse(up, 0) {
		t.Fatal("up pulse expected")
	}
	c.add(100 * time.Millisecond)
	s.Volume(50, -1)
	scr, _ = s.Frame()
	if scr != anim.VolumePulse(down, 0) {
		t.Fatal("down pulse expected, restarted at t=0")
	}
	s.Volume(50, 0) // keeps previous direction
	scr, _ = s.Frame()
	if scr != anim.VolumePulse(down, 0) {
		t.Fatal("dir 0 keeps previous direction")
	}
	// number setting bypasses the pulse
	st := DefaultSettings()
	st.VolumeScreen = "number"
	s.SetSettings(st)
	scr, _ = s.Frame()
	if scr != anim.VolumeNumber(50) {
		t.Fatal("number expected")
	}
}

func TestCommandOverAIThenBack(t *testing.T) {
	icon := flat(77)
	s, c := newScene(Assets{Icons: map[string]*asset.Anim{"next": icon}})
	s.AI(true, "")
	s.Command("next")
	scr, ring := s.Frame()
	want, _ := anim.FlashRing("sweep", "next", 0)
	if scr != anim.Icon(icon, 0) || ring != want {
		t.Fatal("command overlay expected over AI")
	}
	c.add(800 * time.Millisecond) // flash over, icon still up: ring dark
	scr, ring = s.Frame()
	if scr != anim.Icon(icon, 800*time.Millisecond) || lit(ring) {
		t.Fatal("icon with dark ring expected")
	}
	c.add(300 * time.Millisecond)
	s.Frame() // the fade back begins
	c.add(aiFade)
	scr, ring = s.Frame()
	if d := 1100*time.Millisecond + aiFade; scr != anim.AIDots(0, d) || ring != anim.AIRing("carousel", d) {
		t.Fatal("back to AI expected")
	}
}

func TestVolumeOverAI(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "")
	c.add(time.Second)
	s.Volume(40, 1)
	if _, ring := s.Frame(); ring != anim.VolumeRing(40) {
		t.Fatal("volume over AI expected")
	}
	c.add(2 * time.Second)
	s.Frame() // the fade back begins
	c.add(aiFade)
	if _, ring := s.Frame(); ring != anim.AIRing("carousel", 3*time.Second+aiFade) {
		t.Fatal("AI expected after volume")
	}
}

func TestNewerOverlayReplacesOlder(t *testing.T) {
	s, _ := newScene(Assets{})
	s.Volume(40, 1)
	s.Command("play")
	want, _ := anim.FlashRing("sweep", "play", 0)
	if _, ring := s.Frame(); ring != want {
		t.Fatal("command must replace volume")
	}
	s.Volume(40, 1)
	if _, ring := s.Frame(); ring != anim.VolumeRing(40) {
		t.Fatal("volume must replace command")
	}
}

func TestAIScreenAndLevel(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "")
	s.Audio(0.7, [12]float64{})
	c.add(500 * time.Millisecond)
	scr, _ := s.Frame()
	if scr != anim.AIDots(0.7, 500*time.Millisecond) {
		t.Fatal("dots with level expected")
	}
	st := DefaultSettings()
	st.AIScreen = "eq"
	s.SetSettings(st)
	scr, _ = s.Frame()
	if scr != anim.AIEq(0.7, 500*time.Millisecond) {
		t.Fatal("eq expected")
	}
}

func TestAITimeoutIsCallers(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "")
	c.add(10 * time.Minute)
	if _, ring := s.Frame(); !lit(ring) {
		t.Fatal("scene must not time out AI")
	}
	s.AI(false, "")
	s.Frame()
	c.add(aiFade)
	if _, ring := s.Frame(); lit(ring) {
		t.Fatal("AI off must show clock")
	}
}

// The assistant comes and goes smoothly: right after the change the frame is
// still what was on, halfway it is in between, and the fade ends on the layer.
func TestAIFadesInAndOut(t *testing.T) {
	s, c := newScene(Assets{})
	s.Frame()
	s.AI(true, "")
	if _, ring := s.Frame(); lit(ring) {
		t.Fatal("the ring must not jump on at once")
	}
	c.add(aiFade / 2)
	_, half := s.Frame()
	full := anim.AIRing("carousel", aiFade/2)
	if !lit(half) || half == full {
		t.Fatalf("halfway %v, want dimmer than %v", half, full)
	}
	c.add(aiFade)
	if _, ring := s.Frame(); ring != anim.AIRing("carousel", aiFade*3/2) {
		t.Fatal("the fade must end on the ring")
	}
	s.AI(false, "")
	if _, ring := s.Frame(); !lit(ring) {
		t.Fatal("the ring must not jump off at once")
	}
	c.add(aiFade + time.Millisecond)
	scr, ring := s.Frame()
	if lit(ring) || scr != anim.Clock(asset.BuiltinFont(), c.now(), 3) {
		t.Fatal("after the fade: clock, dark ring")
	}
}

// A new state carries on the motion instead of restarting it.
func TestAIStateKeepsTheMotion(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "listening")
	s.Frame()
	c.add(time.Second)
	s.AI(true, "speaking")
	s.Audio(1, [12]float64{})
	s.Frame()
	c.add(aiStateFade)
	s.Frame()
	c.add(10 * time.Second) // the level has been followed by now
	_, ring := s.Frame()
	want := anim.AIRing("carousel", time.Second+aiStateFade+10*time.Second)
	for i := range ring {
		if d := int(ring[i].R) - int(want[i].R); d > 2 || d < -2 {
			t.Fatalf("led %d: %v, want about %v", i, ring[i], want[i])
		}
	}
}

func TestMissingAssetsFallbacks(t *testing.T) {
	s, _ := newScene(Assets{})
	s.Volume(33, -1)
	if scr, _ := s.Frame(); scr != anim.VolumeNumber(33) {
		t.Fatal("number fallback expected")
	}
	s.Command("pause")
	want, _ := anim.FlashRing("sweep", "pause", 0)
	scr, ring := s.Frame()
	if ring != want || scr != (anim.Screen{}) {
		t.Fatal("blank screen with ring flash expected")
	}
}

func TestValidateRejectsUnknown(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mut := range []func(*Settings){
		func(s *Settings) { s.VolumeScreen = "x" },
		func(s *Settings) { s.AIRing = "x" },
		func(s *Settings) { s.AIScreen = "x" },
		func(s *Settings) { s.Flash = "x" },
		func(s *Settings) { s.Music = "x" },
	} {
		s := DefaultSettings()
		mut(&s)
		if s.Validate() == nil {
			t.Fatalf("%+v must be rejected", s)
		}
	}
}

func TestBrightnessSetting(t *testing.T) {
	if DefaultSettings().Brightness != 0 {
		t.Fatal("default brightness must be automatic (0)")
	}
	for _, b := range []int{-1, 101} {
		st := DefaultSettings()
		st.Brightness = b
		if st.Validate() == nil {
			t.Fatalf("brightness %d accepted", b)
		}
	}
	st := DefaultSettings()
	st.Brightness = 40
	if err := st.Validate(); err != nil {
		t.Fatal(err)
	}
	sc := New(Assets{}, time.Now)
	sc.SetSettings(st)
	if sc.Brightness() != 40 {
		t.Fatalf("Brightness() = %d, want 40", sc.Brightness())
	}
}

func TestAIStateChangesFrame(t *testing.T) {
	var rings []anim.Ring
	for _, st := range []string{"listening", "thinking", "speaking", "error"} {
		s, c := newScene(Assets{})
		s.Audio(0.3, [12]float64{})
		s.AI(true, st)
		c.add(100 * time.Millisecond)
		_, ring := s.Frame()
		for i, r := range rings {
			if r == ring {
				t.Fatalf("state %s ring equals state #%d", st, i)
			}
		}
		rings = append(rings, ring)
	}
}

func TestAISpeakingFollowsLevel(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "speaking")
	c.add(100 * time.Millisecond)
	s.Audio(0.1, [12]float64{})
	_, quiet := s.Frame()
	s.Audio(0.9, [12]float64{})
	_, loud := s.Frame()
	if quiet == loud {
		t.Fatal("speaking ring must follow the level")
	}
}

func TestAIErrorTimesOut(t *testing.T) {
	s, c := newScene(Assets{})
	s.AI(true, "error")
	if _, ring := s.Frame(); !lit(ring) {
		t.Fatal("error flash expected")
	}
	c.add(1400 * time.Millisecond)
	s.Frame()
	c.add(200 * time.Millisecond)
	if _, ring := s.Frame(); lit(ring) {
		t.Fatal("error must turn itself off after 1.5s")
	}
}

func TestAIEmptyStateIsListening(t *testing.T) {
	a, ca := newScene(Assets{})
	b, cb := newScene(Assets{})
	a.AI(true, "")
	b.AI(true, "listening")
	ca.add(300 * time.Millisecond)
	cb.add(300 * time.Millisecond)
	ra, sa := a.Frame()
	rb, sb := b.Frame()
	if ra != rb || sa != sb {
		t.Fatal("empty state must equal listening")
	}
}

func pattern(c asset.RGB) *asset.RingPattern {
	var fr [24]asset.RGB
	for i := range fr {
		fr[i] = c
	}
	return &asset.RingPattern{Frames: [][24]asset.RGB{fr}, Delays: []time.Duration{time.Second}, Loop: true}
}

func ringAssets() Assets {
	return Assets{AlarmScreen: flat(10), TimerBell: flat(20), TimerLoop: flat(30),
		AlarmRing: pattern(asset.RGB{R: 200}), TimerRing: pattern(asset.RGB{G: 200})}
}

func TestRingIsOnTop(t *testing.T) {
	s, c := newScene(ringAssets())
	s.Playing(true)
	s.AI(true, "speaking")
	s.Volume(50, 1)
	s.Ring("alarm")
	c.add(40 * time.Millisecond)
	scr, ring := s.Frame()
	if scr[0] != 10 || ring[0] != (asset.RGB{R: 200}) {
		t.Errorf("alarm: screen %d, ring %+v", scr[0], ring[0])
	}
	s.Ring("timer")
	c.add(40 * time.Millisecond)
	scr, ring = s.Frame()
	if scr[0] != 20 || ring[0] != (asset.RGB{G: 200}) {
		t.Errorf("timer: screen %d, ring %+v", scr[0], ring[0])
	}
}

func TestRingEndFadesBack(t *testing.T) {
	s, c := newScene(ringAssets())
	s.Ring("alarm")
	s.Frame()
	s.Ring("")
	c.add(40 * time.Millisecond)
	if _, ring := s.Frame(); !lit(ring) {
		t.Error("the ring went dark at once")
	}
	c.add(aiFade)
	if _, ring := s.Frame(); lit(ring) {
		t.Error("the ring is still on")
	}
}

func TestRingWithoutFiles(t *testing.T) {
	s, c := newScene(Assets{})
	s.Ring("alarm")
	lights := map[bool]bool{}
	for range 20 {
		c.add(50 * time.Millisecond)
		s.Ring("alarm")
		_, ring := s.Frame()
		lights[lit(ring)] = true
	}
	if !lights[true] || !lights[false] {
		t.Errorf("no blink: %v", lights)
	}
}

// ledd must not keep ringing when voiced has gone away.
func TestRingEndsWithoutEvents(t *testing.T) {
	s, c := newScene(ringAssets())
	s.Ring("alarm")
	c.add(eventHold - time.Millisecond)
	if _, ring := s.Frame(); ring[0] != (asset.RGB{R: 200}) {
		t.Error("ended early")
	}
	c.add(time.Millisecond + aiFade)
	s.Frame()
	c.add(aiFade)
	if _, ring := s.Frame(); lit(ring) {
		t.Error("still ringing")
	}
}

func TestTimerAlternatesWithClockSpot(t *testing.T) {
	s, c := newScene(ringAssets())
	s.Timer(65)
	scr, _ := s.Frame()
	if scr[0] != 30 {
		t.Errorf("first the animation: %d", scr[0])
	}
	c.add(timerSwap)
	s.Timer(60)
	scr, _ = s.Frame()
	if want := anim.Clock(asset.BuiltinFont(), time.Date(2000, 1, 1, 1, 0, 0, 0, time.UTC), 3); scr != want {
		t.Error("then the time left")
	}
}

func TestTimerLeavesMusicAndAssistant(t *testing.T) {
	s, _ := newScene(ringAssets())
	s.AI(true, "listening")
	s.Timer(65)
	scr, _ := s.Frame()
	if scr[0] == 30 {
		t.Error("over the assistant")
	}
	s.AI(false, "")
	s.Playing(true)
	scr, _ = s.Frame()
	if scr[0] == 30 {
		t.Error("over the music")
	}
}

func TestTimerGoesWithoutEvents(t *testing.T) {
	s, c := newScene(ringAssets())
	s.Timer(65)
	c.add(eventHold)
	scr, _ := s.Frame()
	if scr[0] == 30 {
		t.Error("still shown")
	}
	s.Timer(65)
	s.Timer(0)
	if scr, _ := s.Frame(); scr[0] == 30 {
		t.Error("shown after the end")
	}
}

func btAssets() Assets {
	ringFr := [24]asset.RGB{}
	for i := range ringFr {
		ringFr[i] = asset.RGB{B: 90}
	}
	return Assets{
		BTConnect:     &asset.Anim{Frames: [][]uint8{make([]uint8, asset.ScreenW*asset.ScreenH), flat(7).Frames[0]}, Delays: []time.Duration{300 * time.Millisecond, 500 * time.Millisecond}},
		BTDisconnect:  flat(9),
		BTPlayingRing: &asset.RingPattern{Frames: [][24]asset.RGB{ringFr}, Delays: []time.Duration{time.Second}, Loop: true},
		AlarmRing:     &asset.RingPattern{Frames: [][24]asset.RGB{{{R: 255}}}, Delays: []time.Duration{time.Second}, Loop: true},
	}
}

func TestBTShotOverlay(t *testing.T) {
	s, c := newScene(btAssets())
	s.Frame()
	s.BTShot("connect")
	c.add(40 * time.Millisecond)
	scr, _ := s.Frame()
	if s.layer != "bt:connect" {
		t.Fatalf("layer %q", s.layer)
	}
	if scr != anim.Anim(btAssets().BTConnect, 0) {
		t.Error("screen is not the connect animation")
	}
	c.add(500 * time.Millisecond)
	scr, _ = s.Frame()
	if scr[0] != 7 {
		t.Errorf("second frame: %d", scr[0])
	}
	c.add(400 * time.Millisecond) // past 800 ms
	s.Frame()
	if s.layer != "clock" {
		t.Errorf("after the animation: %q", s.layer)
	}
	s.BTShot("disconnect")
	c.add(40 * time.Millisecond)
	if scr, _ = s.Frame(); s.layer != "bt:disconnect" || scr[0] != 9 {
		t.Errorf("disconnect: %q %d", s.layer, scr[0])
	}
}

func TestBTShotWithoutFiles(t *testing.T) {
	s, c := newScene(Assets{})
	s.BTShot("connect")
	seen := map[bool]bool{}
	for range 10 {
		c.add(100 * time.Millisecond)
		_, ring := s.Frame()
		if s.layer != "bt:connect" {
			break
		}
		seen[lit(ring)] = true
		if lit(ring) && ring[0].B == 0 {
			t.Fatal("blink is not blue")
		}
	}
	if !seen[true] || !seen[false] {
		t.Errorf("no blue blink: %v", seen)
	}
	c.add(time.Second)
	s.Frame()
	if s.layer != "clock" {
		t.Errorf("fallback shot did not end: %q", s.layer)
	}
}

func TestBTShotOnAtOnceOverAI(t *testing.T) {
	s, c := newScene(btAssets())
	s.AI(true, "listening")
	s.Frame()
	s.BTShot("connect")
	c.add(40 * time.Millisecond)
	scr, _ := s.Frame()
	if scr != anim.Anim(btAssets().BTConnect, 40*time.Millisecond) {
		t.Error("the shot faded in over the assistant")
	}
}

func TestBTPlayingRing(t *testing.T) {
	s, c := newScene(btAssets())
	s.BT("playing")
	c.add(40 * time.Millisecond)
	_, ring := s.Frame()
	if s.layer != "music" {
		t.Fatalf("layer %q", s.layer)
	}
	if ring[3] != (asset.RGB{B: 90}) {
		t.Errorf("ring %+v", ring[3])
	}
	s2, c2 := newScene(Assets{})
	s2.BT("playing")
	c2.add(40 * time.Millisecond)
	_, ring = s2.Frame()
	if !lit(ring) || ring[0].B == 0 || ring[0].R != 0 {
		t.Errorf("fallback ring %+v", ring[0])
	}
}

func TestBTVisiblePulse(t *testing.T) {
	s, c := newScene(Assets{})
	s.BT("visible")
	vals := map[uint8]bool{}
	for range 40 {
		c.add(50 * time.Millisecond)
		s.BT("visible")
		scr, ring := s.Frame()
		if s.layer != "bt:visible" {
			t.Fatalf("layer %q", s.layer)
		}
		if scr != anim.Clock(asset.BuiltinFont(), c.now(), 3) {
			t.Fatal("screen is not the clock")
		}
		if ring[0].B == 0 || ring[0].R != 0 {
			t.Fatalf("ring %+v", ring[0])
		}
		vals[ring[0].B] = true
	}
	if len(vals) < 3 {
		t.Error("the ring does not pulse")
	}
}

func TestBTLayerOrder(t *testing.T) {
	s, c := newScene(btAssets())
	s.BT("visible")
	s.AI(true, "listening")
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "ai:listening" {
		t.Errorf("assistant must beat visible: %q", s.layer)
	}
	s.AI(false, "")
	s.Timer(60)
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "bt:visible" {
		t.Errorf("visible must beat the timer: %q", s.layer)
	}
	s.Volume(30, 1)
	s.BTShot("connect")
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "volume" {
		t.Errorf("volume must beat the shot: %q", s.layer)
	}
}

func TestRingBeatsBT(t *testing.T) {
	s, c := newScene(btAssets())
	s.BT("playing")
	s.BTShot("connect")
	s.Ring("alarm")
	c.add(40 * time.Millisecond)
	_, ring := s.Frame()
	if s.layer != "ring:alarm" || ring[0] != (asset.RGB{R: 255}) {
		t.Errorf("layer %q ring %+v", s.layer, ring[0])
	}
}

func TestBTStateExpires(t *testing.T) {
	s, c := newScene(btAssets())
	s.BT("playing")
	c.add(40 * time.Millisecond)
	s.Frame()
	c.add(eventHold - 100*time.Millisecond)
	s.Frame()
	if s.layer != "music" {
		t.Fatalf("expired early: %q", s.layer)
	}
	c.add(200 * time.Millisecond)
	s.Frame()
	if s.layer != "clock" {
		t.Errorf("state not lifted: %q", s.layer)
	}
	s.BT("visible")
	s.BT("")
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "clock" {
		t.Errorf("BT(\"\") did not clear: %q", s.layer)
	}
}

func TestAirPlayRingAndPriority(t *testing.T) {
	s, c := newScene(Assets{})
	s.AirPlayShot("connect")
	c.add(40 * time.Millisecond)
	_, ring := s.Frame()
	if s.layer != "airplay:connect" || !lit(ring) {
		t.Fatalf("connect layer=%q ring=%+v", s.layer, ring[0])
	}
	c.add(btShotFallback)
	s.AirPlay("playing")
	_, ring = s.Frame()
	if s.layer != "music" || ring[0] != airplayColor {
		t.Fatalf("playing layer=%q ring=%+v, want %+v", s.layer, ring[0], airplayColor)
	}

	// AI beats AirPlay.
	s.AI(true, "listening")
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "ai:listening" {
		t.Fatalf("AI must beat AirPlay: %q", s.layer)
	}
	s.AI(false, "")
	c.add(aiFade)
	s.AirPlay("playing")
	s.Frame()

	// Alarm beats AirPlay.
	s.Ring("alarm")
	c.add(40 * time.Millisecond)
	s.Frame()
	if s.layer != "ring:alarm" {
		t.Fatalf("alarm must beat AirPlay: %q", s.layer)
	}
	s.Ring("")
	c.add(aiFade)
	// Without repeated AirPlay("playing"), state expires after eventHold.
	c.add(eventHold)
	s.Frame()
	if s.layer != "clock" {
		t.Fatalf("AirPlay state did not expire: %q", s.layer)
	}
}
