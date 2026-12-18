package assistant

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

const rate = 16000

func samples(d time.Duration) int { return int(d * rate / time.Second) }

// noise is white noise at about dbfs RMS.
func noise(r *rand.Rand, d time.Duration, dbfs float64) []int16 {
	amp := 32768 * math.Pow(10, dbfs/20)
	out := make([]int16, samples(d))
	for i := range out {
		out[i] = int16(r.NormFloat64() * amp)
	}
	return out
}

// tone is a 300 Hz sine at about dbfs RMS, standing in for speech.
func tone(d time.Duration, dbfs float64) []int16 {
	amp := 32768 * math.Pow(10, dbfs/20) * math.Sqrt2
	out := make([]int16, samples(d))
	for i := range out {
		out[i] = int16(amp * math.Sin(2*math.Pi*300*float64(i)/rate))
	}
	return out
}

const (
	quietDB  = -60
	speechDB = -25
	block    = 1000 // not a multiple of the 480-sample frame
)

// feed pushes pcm in odd-sized blocks and returns the first non-pending
// result with how much audio it took to get there.
func feed(e *endpointer, pcm []int16) (epResult, time.Duration) {
	for i := 0; i < len(pcm); i += block {
		j := min(i+block, len(pcm))
		if r := e.push(pcm[i:j]); r != epPending {
			return r, time.Duration(j) * time.Second / rate
		}
	}
	return epPending, time.Duration(len(pcm)) * time.Second / rate
}

func concat(parts ...[]int16) []int16 {
	var out []int16
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func near(got, want, tol time.Duration) bool { return got >= want-tol && got <= want+tol }

func TestVADStartEndAndLimits(t *testing.T) {
	r := rand.New(rand.NewSource(1))

	e := newEndpointer(startLimit, floorDefault, nil, nil)
	if res, at := feed(e, noise(r, 3900*time.Millisecond, quietDB)); res != epPending {
		t.Fatalf("silence: %v after %v, want pending before 4 s", res, at)
	}
	if res, _ := feed(e, noise(r, 200*time.Millisecond, quietDB)); res != epNoSpeech {
		t.Fatalf("silence 4.1 s: %v, want noSpeech", res)
	}

	e = newEndpointer(startLimit, floorDefault, nil, nil)
	pcm := concat(noise(r, 500*time.Millisecond, quietDB), tone(time.Second, speechDB), noise(r, 2*time.Second, quietDB))
	res, at := feed(e, pcm)
	if res != epDone {
		t.Fatalf("speech: %v, want done", res)
	}
	if !near(at, 2200*time.Millisecond, 60*time.Millisecond) {
		t.Errorf("ended after %v of audio, want 1 s speech + 0.7 s silence after 0.5 s", at)
	}
	if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, 1450*time.Millisecond, 60*time.Millisecond) {
		t.Errorf("utterance %v, want about 1.45 s with pre-roll and hangover", d)
	}

	e = newEndpointer(startLimit, floorDefault, nil, nil)
	res, _ = feed(e, concat(noise(r, 500*time.Millisecond, quietDB), tone(12*time.Second, speechDB)))
	if res != epDone {
		t.Fatalf("long speech: %v, want done", res)
	}
	if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, maxUtterance, 30*time.Millisecond) {
		t.Errorf("long utterance %v, want cut at %v", d, maxUtterance)
	}
}

func TestVADSpeechRightAway(t *testing.T) {
	// The command often follows the wake word without a pause.
	e := newEndpointer(startLimit, floorDefault, nil, nil)
	r := rand.New(rand.NewSource(2))
	res, _ := feed(e, concat(tone(time.Second, speechDB), noise(r, time.Second, quietDB)))
	if res != epDone {
		t.Fatalf("got %v, want done", res)
	}
	if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, 1150*time.Millisecond, 60*time.Millisecond) {
		t.Errorf("utterance %v, want about 1.15 s", d)
	}
}

// seeded is the floor after the given pre-Wake audio.
func seeded(pre ...[]int16) float64 {
	var l levels
	for _, p := range pre {
		for i := 0; i < len(p); i += block {
			l.push(p[i:min(i+block, len(p))])
		}
	}
	return l.floor()
}

func TestVADFloorDefault(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	if f := seeded(noise(r, 1400*time.Millisecond, -40)); f != floorDefault {
		t.Errorf("floor from 0.4 s of usable history = %.1f, want the default %v", f, floorDefault)
	}
	if f := seeded(noise(r, 3*time.Second, -90)); f != floorMin {
		t.Errorf("floor over silence = %.1f, want clamped to %v", f, floorMin)
	}
}

func TestVADQuietRequestRightAfterWake(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	e := newEndpointer(startLimit, seeded(noise(r, 3*time.Second, quietDB)), nil, nil)
	res, _ := feed(e, concat(tone(time.Second, -40), noise(r, time.Second, quietDB)))
	if res != epDone {
		t.Fatalf("quiet request: %v, want done", res)
	}
}

func TestVADSteadyBackgroundNoStart(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	e := newEndpointer(startLimit, seeded(noise(r, 3*time.Second, -35)), nil, nil)
	if res, at := feed(e, noise(r, startLimit+100*time.Millisecond, -35)); res != epNoSpeech {
		t.Fatalf("steady background: %v after %v, want noSpeech", res, at)
	}
}

func TestVADFloorIgnoresTriggerWord(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	f := seeded(noise(r, 2*time.Second, quietDB), tone(time.Second, speechDB))
	if f < quietDB-2 || f > quietDB+2 {
		t.Errorf("floor %.1f, want about %v (the trigger word left out)", f, quietDB)
	}
}

func TestVADHangover(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	e := newEndpointer(startLimit, floorDefault, nil, nil)
	speech := concat(noise(r, 500*time.Millisecond, quietDB), tone(time.Second, speechDB))
	if res, _ := feed(e, concat(speech, noise(r, time.Second, quietDB))); res != epDone {
		t.Fatalf("got %v, want done", res)
	}
	// The utterance begins 300 ms before the speech, at 0.2 s.
	after := len(e.utterance()) - (len(speech) - samples(200*time.Millisecond))
	if after < samples(hangover) {
		t.Errorf("utterance keeps %v after the speech, want at least %v", time.Duration(after)*time.Second/rate, hangover)
	}
}

func TestRecentKeepsTheLastSamples(t *testing.T) {
	var r recent
	if got := r.appendTo(nil); len(got) != 0 {
		t.Fatalf("empty ring gave %d samples", len(got))
	}
	next := int16(0)
	var all []int16
	for _, n := range []int{100, 1000, 7999, 3, seedLen + 17, 2500} {
		blk := make([]int16, n)
		for i := range blk {
			blk[i] = next
			next++
		}
		r.push(blk)
		all = append(all, blk...)
		want := all[max(0, len(all)-seedLen):]
		got := r.appendTo(make([]int16, 0, seedLen))
		if len(got) != len(want) || got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
			t.Fatalf("after %d: got %d samples [%d..%d], want %d [%d..%d]", len(all), len(got), got[0], got[len(got)-1], len(want), want[0], want[len(want)-1])
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("after %d: sample %d = %d, want %d", len(all), i, got[i], want[i])
			}
		}
	}
	if n := testing.AllocsPerRun(100, func() { r.push(all[:1000]) }); n != 0 {
		t.Errorf("push allocates %v times", n)
	}
}

// fakeSpeechDetector scripts per-30ms-frame probabilities based on the RMS of
// the delayed frame (to test lookahead compensation and non-speech filtering).
// A frame whose sample amplitude matches tagNonSpeech stays low-prob even when
// loud, while positive scripted probabilities pass through.
type fakeSpeechDetector struct {
	thr       float64
	lookahead int
	lagFrames int // 30ms frames matching lookahead (for delaying scripted probs)
	probs     []float32
	at        int
	resets    int
}

func newFakeSpeechDetector(lookahead int, probs []float32) *fakeSpeechDetector {
	return &fakeSpeechDetector{
		thr:       0.9,
		lookahead: lookahead,
		lagFrames: (lookahead + 2) / 3,
		probs:     probs,
	}
}

func (f *fakeSpeechDetector) Threshold() float64 { return f.thr }
func (f *fakeSpeechDetector) Lookahead() int     { return f.lookahead }
func (f *fakeSpeechDetector) Reset() {
	f.at = 0
	f.resets++
}
func (f *fakeSpeechDetector) Push(pcm []float32, onFrame func(float32)) {
	for n := 0; n+frameLen <= len(pcm); n += frameLen {
		idx := f.at - f.lagFrames
		f.at++
		if idx < 0 || onFrame == nil {
			continue
		}
		var p float32
		if idx < len(f.probs) {
			p = f.probs[idx]
		}
		onFrame(p)
	}
}

func scriptFrames(segs ...struct {
	n    int
	prob float32
}) []float32 {
	var out []float32
	for _, s := range segs {
		for range s.n {
			out = append(out, s.prob)
		}
	}
	return out
}

func TestEndpointerNeuralVAD(t *testing.T) {
	for _, lag := range []int{0, 11} {
		t.Run(fmt.Sprintf("lookahead_%d", lag), func(t *testing.T) {
			// Loud non-speech does not start because VAD says prob=0.05.
			loudNonSpeech := noise(rand.New(rand.NewSource(1)), startLimit+time.Second, speechDB)
			probs := scriptFrames(struct {
				n    int
				prob float32
			}{200, 0.05})
			e := newEndpointer(startLimit, floorDefault, nil, newFakeSpeechDetector(lag, probs))
			if res, _ := feed(e, loudNonSpeech); res != epNoSpeech {
				t.Fatalf("loud non-speech: %v, want epNoSpeech", res)
			}

			// 500ms quiet (17 frames), 1s speech (33 frames) with hysteresis (0.95 -> 0.65), then 1.5s silence.
			probs = scriptFrames(
				struct {
					n    int
					prob float32
				}{17, 0.05},
				struct {
					n    int
					prob float32
				}{5, 0.95},
				struct {
					n    int
					prob float32
				}{28, 0.65}, // below startThr (0.9) but above stayThr (0.5)
				struct {
					n    int
					prob float32
				}{60, 0.05},
			)
			e = newEndpointer(startLimit, floorDefault, nil, newFakeSpeechDetector(lag, probs))
			pcm := noise(rand.New(rand.NewSource(2)), 3*time.Second, quietDB)
			res, at := feed(e, pcm)
			if res != epDone {
				t.Fatalf("speech: %v, want epDone", res)
			}
			wantEnd := 1500*time.Millisecond + endQuiet + time.Duration(e.lagFrames)*frameDur
			if !near(at, wantEnd, 60*time.Millisecond) {
				t.Fatalf("ended after %v, want ~%v", at, wantEnd)
			}
			if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, 1450*time.Millisecond, 60*time.Millisecond) {
				t.Fatalf("utterance %v, want ~1.45 s (pre-roll + speech + hangover)", d)
			}

			// Speech right across wake: acrossWake compensated for lag takes from=0.
			probsImmediate := scriptFrames(
				struct {
					n    int
					prob float32
				}{33, 0.95},
				struct {
					n    int
					prob float32
				}{60, 0.05},
			)
			seed := noise(rand.New(rand.NewSource(3)), 300*time.Millisecond, quietDB)
			e = newEndpointer(startLimit, floorDefault, seed, newFakeSpeechDetector(lag, probsImmediate))
			if res, _ := feed(e, noise(rand.New(rand.NewSource(4)), 3*time.Second, quietDB)); res != epDone {
				t.Fatalf("acrossWake: %v, want epDone", res)
			}
			if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, 1450*time.Millisecond, 60*time.Millisecond) {
				t.Fatalf("acrossWake utterance %v, want ~1.45 s (seed + speech + hangover)", d)
			}

			// Long continuous speech cuts at maxUtterance.
			longProbs := scriptFrames(
				struct {
					n    int
					prob float32
				}{17, 0.05},
				struct {
					n    int
					prob float32
				}{500, 0.95},
			)
			e = newEndpointer(startLimit, floorDefault, nil, newFakeSpeechDetector(lag, longProbs))
			if res, _ := feed(e, noise(rand.New(rand.NewSource(5)), 12*time.Second, quietDB)); res != epDone {
				t.Fatalf("long utterance: %v, want epDone", res)
			}
			if d := time.Duration(len(e.utterance())) * time.Second / rate; !near(d, maxUtterance, 30*time.Millisecond) {
				t.Fatalf("long utterance %v, want %v", d, maxUtterance)
			}
		})
	}
}

func TestVoiceWatchNeuralVAD(t *testing.T) {
	// 1. Speech hysteresis and end on scripted probs with lookahead=11.
	probs := scriptFrames(
		struct {
			n    int
			prob float32
		}{6, 0.05}, // silence
		struct {
			n    int
			prob float32
		}{4, 0.95}, // start (>=0.9)
		struct {
			n    int
			prob float32
		}{10, 0.65}, // stays speaking (>=0.5)
		struct {
			n    int
			prob float32
		}{30, 0.1}, // ends after endQuiet
	)
	fd := newFakeSpeechDetector(11, probs)
	var w voiceWatch
	w.initVAD(fd)
	w.arm()
	if fd.resets != 1 {
		t.Fatalf("arm resets = %d, want 1", fd.resets)
	}
	quietPCM := noise(rand.New(rand.NewSource(1)), 180*time.Millisecond, quietDB)
	if w.push(quietPCM) {
		t.Fatalf("ev during initial quiet: %v", w.ev)
	}
	// Push until evStart.
	var gotStart, gotEnd bool
	chunk := make([]int16, 320) // 20 ms, non-multiple of 480
	for i := 0; i < 100; i++ {
		w.push(chunk)
		if w.ev&evStart != 0 {
			gotStart = true
			w.ev &^= evStart
		}
		if w.ev&evEnd != 0 {
			gotEnd = true
			break
		}
	}
	if !gotStart || !gotEnd {
		t.Fatalf("start=%v end=%v, want both", gotStart, gotEnd)
	}

	// 2. Barge-in requires BOTH aligned loud level (>= -25 dBFS) AND neural speech (>= 0.5).
	bangProbs := scriptFrames(struct {
		n    int
		prob float32
	}{40, 0.05}) // loud non-speech bang
	var wb voiceWatch
	wb.initVAD(newFakeSpeechDetector(11, bangProbs))
	wb.arm()
	wb.push(tone(500*time.Millisecond, -15))
	if wb.ev&evLoud != 0 {
		t.Fatalf("loud non-speech triggered evLoud")
	}

	// Quiet speech (-33 dBFS, like assistant echo residual) must not trigger evLoud.
	echoProbs := scriptFrames(struct {
		n    int
		prob float32
	}{40, 0.95})
	var we voiceWatch
	we.initVAD(newFakeSpeechDetector(11, echoProbs))
	we.arm()
	we.push(tone(500*time.Millisecond, -33))
	if we.ev&evLoud != 0 {
		t.Fatalf("quiet speech triggered evLoud")
	}

	// Loud speech (-18 dBFS) THEN dropping quiet during the 120ms lookahead still fires evLoud
	// because db is aligned with the delayed neural prediction!
	bargeProbs := scriptFrames(struct {
		n    int
		prob float32
	}{10, 0.95})
	var wl voiceWatch
	wl.initVAD(newFakeSpeechDetector(11, bargeProbs))
	wl.arm()
	wl.push(concat(tone(150*time.Millisecond, -18), make([]int16, 200*rate/1000)))
	if wl.ev&evLoud == 0 {
		t.Fatalf("aligned loud speech did not trigger evLoud (ev=%v)", wl.ev)
	}

	// 3. Zero heap allocations in steady state.
	var wa voiceWatch
	wa.initVAD(newFakeSpeechDetector(11, nil))
	wa.arm()
	blk := make([]int16, 320)
	wa.push(blk)
	if n := testing.AllocsPerRun(100, func() { wa.push(blk) }); n != 0 {
		t.Errorf("voiceWatch.push allocates %v times", n)
	}
}
