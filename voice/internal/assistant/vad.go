package assistant

import (
	"math"
	"slices"
	"time"
)

const (
	sampleRate = 16000
	frameLen   = 480 // 30 ms at 16 kHz
	frameDur   = 30 * time.Millisecond

	// speechAbove is how far over the noise floor a frame counts as speech.
	speechAbove = 9.0 // dB
	// startFrames speech frames in a row start the utterance.
	startFrames = 3
	// endQuiet below the threshold after the start ends it.
	endQuiet = 700 * time.Millisecond
	// preRoll is the audio kept from before the first speech frame.
	preRoll = 300 * time.Millisecond
	// maxUtterance bounds the utterance, pre-roll included.
	maxUtterance = 10 * time.Second

	// hangover is kept after the last speech frame for trailing consonants.
	hangover = 150 * time.Millisecond
	// acrossWake: a start this soon after the listen opens means the speech
	// ran across the wake, so the utterance takes the whole seed.
	acrossWake = 100 * time.Millisecond

	vadAudioScale = 1.0 / 64  // channel 0 x1 -> ycmd.InputGain
	vadLiveScale  = 1.0 / 128 // channel 0 xLiveGain (2) -> ycmd.InputGain
	vadStayMax    = 0.5       // hysteresis threshold while already in speech
	bargeInVADFor = 90 * time.Millisecond

	// The noise floor comes from the audio before the listen starts: a low
	// percentile of the frames in the last floorWindow, leaving out the most
	// recent floorSkip (the trigger word, or the reply's tail).
	floorWindow  = 3 * time.Second
	floorSkip    = time.Second
	floorMinUse  = 500 * time.Millisecond // less history than this: floorDefault
	floorPct     = 0.2
	floorMin     = -70.0 // dBFS; digital silence would make any hiss speech
	floorMax     = -30.0 // dBFS
	floorDefault = -60.0
)

type epResult int

const (
	epPending  epResult = iota
	epNoSpeech          // no start within the limit
	epDone              // the utterance ended or hit maxUtterance
	epStalled           // audio stopped arriving (the session's guard; never from push)
)

func (r epResult) String() string {
	return [...]string{"pending", "noSpeech", "done", "stalled"}[r]
}

// SpeechDetector scores 16 kHz audio (at ycmd.InputGain scale) with the
// probability of human speech in [0, 1], one value per 10 ms frame.
type SpeechDetector interface {
	Push(pcm []float32, onFrame func(prob float32))
	Reset()
	Threshold() float64
	Lookahead() int
}

// endpointer finds one utterance in a stream of 16 kHz audio, frame by
// frame. It is fed blocks of any size. Its noise floor is fixed for the
// listen: frames before the start may be the request itself.
type endpointer struct {
	startLimit int // frames to wait for the start
	floor      float64

	vad       SpeechDetector
	lagFrames int
	startThr  float32
	stayThr   float32
	fbuf      [frameLen]float32
	maxP      float32
	onProb    func(float32)

	buf    []int16 // all audio taken in, whole frames only
	part   []int16 // the unfinished frame
	frames int     // live frames, after the seed
	seeded int     // seed samples at the front of buf; pre-roll only

	run     int // speech frames in a row before the start
	started bool
	from    int // sample where the utterance begins (pre-roll included)
	lastEnd int // sample after the last speech frame
	quiet   int // quiet frames in a row after the start
	end     int // sample where the utterance ends, once done
	res     epResult
}

// newEndpointer starts a listen. seed is audio from before it opened: it
// never starts the utterance or counts towards its end, it only gives
// pre-roll (whole frames are kept, the newest). When vad is non-nil it
// drives speech detection instead of the noise-floor energy threshold.
func newEndpointer(startLimit time.Duration, floor float64, seed []int16, vad SpeechDetector) *endpointer {
	seed = seed[len(seed)%frameLen:]
	e := &endpointer{
		startLimit: int(startLimit / frameDur),
		floor:      floor,
		vad:        vad,
		buf:        append([]int16(nil), seed...),
		seeded:     len(seed),
	}
	if vad != nil {
		e.lagFrames = (vad.Lookahead() + 2) / 3
		e.startThr = float32(vad.Threshold())
		e.stayThr = min(float32(vadStayMax), e.startThr)
		e.onProb = func(p float32) { e.maxP = max(e.maxP, p) }
	}
	return e
}

// push takes in pcm and says whether the utterance is over.
func (e *endpointer) push(pcm []int16) epResult {
	for len(pcm) > 0 && e.res == epPending {
		n := min(frameLen-len(e.part), len(pcm))
		e.part = append(e.part, pcm[:n]...)
		pcm = pcm[n:]
		if len(e.part) == frameLen {
			e.buf = append(e.buf, e.part...)
			e.part = e.part[:0]
			fr := e.buf[len(e.buf)-frameLen:]
			if e.vad == nil {
				e.frame(level(fr), -1)
				continue
			}
			for i, s := range fr {
				e.fbuf[i] = float32(s) * vadAudioScale
			}
			e.maxP = 0
			e.vad.Push(e.fbuf[:], e.onProb)
			e.frame(0, e.maxP)
		}
	}
	return e.res
}

// utterance is the audio found, once push returned epDone.
func (e *endpointer) utterance() []int16 { return e.buf[e.from:e.end] }

func (e *endpointer) frame(db float64, prob float32) {
	i := e.frames
	e.frames++
	var speech bool
	if e.vad == nil {
		speech = db >= e.floor+speechAbove
	} else if !e.started {
		speech = prob >= e.startThr
	} else {
		speech = prob >= e.stayThr
	}
	if !e.started {
		if !speech {
			e.run = 0
		} else if e.run++; e.run >= startFrames {
			e.started = true
			firstFrame := max(0, i-startFrames+1-e.lagFrames)
			first := e.seeded + firstFrame*frameLen
			e.from = max(0, first-samplesIn(preRoll))
			if time.Duration(max(0, e.frames-e.lagFrames))*frameDur <= acrossWake {
				e.from = 0
			}
			e.lastEnd = max(e.from, len(e.buf)-e.lagFrames*frameLen)
		}
		if !e.started && e.frames >= e.startLimit+e.lagFrames {
			e.res = epNoSpeech
		}
		return
	}
	if speech {
		e.quiet = 0
		e.lastEnd = max(e.from, len(e.buf)-e.lagFrames*frameLen)
	} else {
		e.quiet++
	}
	switch {
	case len(e.buf)-e.lagFrames*frameLen-e.from >= samplesIn(maxUtterance):
		e.end, e.res = e.from+samplesIn(maxUtterance), epDone
	case e.quiet >= int(endQuiet/frameDur):
		e.end, e.res = min(e.lastEnd+samplesIn(hangover), len(e.buf)), epDone
	}
}

// levels keeps the dBFS of the recent 30 ms frames, for the noise floor.
// It is fed every block, so push is cheap: one pass over the samples.
type levels struct {
	ring   [floorWindow / frameDur]float64
	frames int // frames written in all
	sum    float64
	n      int // samples in the unfinished frame
}

func (l *levels) push(pcm []int16) {
	for _, v := range pcm {
		l.sum += float64(v) * float64(v)
		if l.n++; l.n == frameLen {
			l.ring[l.frames%len(l.ring)] = 10*math.Log10(l.sum/frameLen+1e-9) - 90.3
			l.frames++
			l.sum, l.n = 0, 0
		}
	}
}

// floor is the noise floor for a listen starting now.
func (l *levels) floor() float64 {
	have := min(l.frames, len(l.ring))
	use := have - int(floorSkip/frameDur)
	if use < int(floorMinUse/frameDur) {
		return floorDefault
	}
	db := make([]float64, 0, use)
	for i := l.frames - have; i < l.frames-have+use; i++ {
		db = append(db, l.ring[i%len(l.ring)])
	}
	slices.Sort(db)
	return min(max(db[int(floorPct*float64(use))], floorMin), floorMax)
}

// seedLen is the raw audio kept from before a listen opens: the wake fires
// up to ~400 ms after the trigger word, and the request may start at once.
const seedLen = sampleRate / 2

// recent keeps the last seedLen samples. push is a copy, no allocation.
type recent struct {
	ring [seedLen]int16
	n    int // samples written in all
}

func (r *recent) push(pcm []int16) {
	if len(pcm) > len(r.ring) {
		r.n += len(pcm) - len(r.ring)
		pcm = pcm[len(pcm)-len(r.ring):]
	}
	i := r.n % len(r.ring)
	c := copy(r.ring[i:], pcm)
	copy(r.ring[:], pcm[c:])
	r.n += len(pcm)
}

// appendTo appends the kept samples, oldest first.
func (r *recent) appendTo(dst []int16) []int16 {
	have := min(r.n, len(r.ring))
	i := (r.n - have) % len(r.ring)
	if i+have <= len(r.ring) {
		return append(dst, r.ring[i:i+have]...)
	}
	dst = append(dst, r.ring[i:]...)
	return append(dst, r.ring[:have-(len(r.ring)-i)]...)
}

func samplesIn(d time.Duration) int { return int(d * sampleRate / time.Second) }

// level is a frame's RMS in dBFS.
func level(pcm []int16) float64 {
	var e float64
	for _, s := range pcm {
		e += float64(s) * float64(s)
	}
	return 10*math.Log10(e/float64(max(len(pcm), 1))+1e-9) - 90.3
}

const (
	// bargeInDBFS is the LiveAudio level (channel 0 ×LiveGain, LiveGain = 2)
	// that, held for bargeInFor while the reply plays, cuts the reply off.
	// Measured on the station (ledger, Task 1; channel 0 ×1): the assistant's
	// own voice leaves a residual of p99 ≈ −39 dBFS, the user's speech at
	// 1–3 m peaks at p99 ≈ −22…−24 dBFS. −31 dBFS ×1 sits between, +6 dB of
	// gain makes it −25.
	bargeInDBFS = -25.0
	bargeInFor  = 150 * time.Millisecond
)

// silentDB is below any frame: the peak of nothing heard yet.
const silentDB = -120.0

// voiceEvent is what the voice watch saw since it was last read.
type voiceEvent uint8

const (
	evStart voiceEvent = 1 << iota // the user started speaking
	evEnd                          // and stopped
	evLoud                         // loud enough for long enough to barge in
)

// voiceWatch is the local VAD on the LiveAudio stream: the neural speech
// detector when available (or the noise-floor threshold otherwise), plus the
// absolute barge-in level. It is fed every block, under amu.
type voiceWatch struct {
	lv    levels
	seen  int // lv frames already judged
	floor float64

	vad       SpeechDetector
	part      [frameLen]int16
	partN     int
	fbuf      [frameLen]float32
	lagFrames int
	startThr  float32
	stayThr   float32
	maxP      float32
	onProb    func(float32)

	run, quiet, loud int
	speaking         bool
	ev               voiceEvent
	peak             float64 // the loudest frame since the last readPeak
}

func (w *voiceWatch) initVAD(vad SpeechDetector) {
	w.vad = vad
	w.lagFrames = (vad.Lookahead() + 2) / 3
	w.startThr = float32(vad.Threshold())
	w.stayThr = min(float32(vadStayMax), w.startThr)
	w.onProb = func(p float32) { w.maxP = max(w.maxP, p) }
}

// arm takes a new noise floor from the recent audio and forgets the past.
func (w *voiceWatch) arm() {
	w.floor = w.lv.floor()
	w.run, w.quiet, w.loud, w.speaking, w.ev = 0, 0, 0, false, 0
	if w.vad != nil {
		w.vad.Reset()
	}
}

// push takes in pcm and reports whether a new event was noted.
func (w *voiceWatch) push(pcm []int16) bool {
	if w.vad == nil {
		w.lv.push(pcm)
		before := w.ev
		w.seen = max(w.seen, w.lv.frames-len(w.lv.ring))
		for ; w.seen < w.lv.frames; w.seen++ {
			w.frame(w.lv.ring[w.seen%len(w.lv.ring)], -1)
		}
		return w.ev != before
	}
	before := w.ev
	for len(pcm) > 0 {
		n := min(frameLen-w.partN, len(pcm))
		copy(w.part[w.partN:], pcm[:n])
		w.partN += n
		pcm = pcm[n:]
		if w.partN < frameLen {
			continue
		}
		w.partN = 0
		w.lv.push(w.part[:])
		for i, s := range w.part {
			w.fbuf[i] = float32(s) * vadLiveScale
		}
		w.maxP = 0
		w.vad.Push(w.fbuf[:], w.onProb)
		db := w.lv.ring[(w.lv.frames-1)%len(w.lv.ring)]
		w.seen = w.lv.frames
		w.frame(db, w.maxP)
	}
	return w.ev != before
}

func (w *voiceWatch) frame(db float64, prob float32) {
	w.peak = max(w.peak, db)
	if w.vad == nil {
		if db < bargeInDBFS {
			w.loud = 0
		} else if w.loud++; w.loud == int(bargeInFor/frameDur) {
			w.ev |= evLoud
		}
	} else {
		dbAligned := db
		if w.lagFrames > 0 && w.lv.frames > w.lagFrames {
			dbAligned = w.lv.ring[(w.lv.frames-1-w.lagFrames)%len(w.lv.ring)]
		}
		if dbAligned < bargeInDBFS || prob < w.stayThr {
			w.loud = 0
		} else if w.loud++; w.loud == int(bargeInVADFor/frameDur) {
			w.ev |= evLoud
		}
	}
	var speech bool
	if w.vad == nil {
		speech = db >= w.floor+speechAbove
	} else if !w.speaking {
		speech = prob >= w.startThr
	} else {
		speech = prob >= w.stayThr
	}
	if !w.speaking {
		if !speech {
			w.run = 0
		} else if w.run++; w.run >= startFrames {
			w.speaking, w.run, w.quiet = true, 0, 0
			w.ev |= evStart
		}
		return
	}
	if speech {
		w.quiet = 0
	} else if w.quiet++; w.quiet >= int(endQuiet/frameDur) {
		w.speaking = false
		w.ev |= evEnd
	}
}
