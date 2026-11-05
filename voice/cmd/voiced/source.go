package main

import (
	"log"
	"os/exec"
	"strconv"
	"sync"

	"voice/internal/bt"
	"voice/internal/volume"
)

// Media key codes for `input keyevent`: what the Bluetooth stack sends on to
// the phone as AVRCP commands.
const (
	keyPlay  = 126 // KEYCODE_MEDIA_PLAY
	keyPause = 127 // KEYCODE_MEDIA_PAUSE
	keyNext  = 87  // KEYCODE_MEDIA_NEXT
	keyPrev  = 88  // KEYCODE_MEDIA_PREVIOUS
)

// soloistCtl is the transport part of the Soloist client.
type soloistCtl interface {
	Pause() error
	Play() error
	Next() error
	Prev() error
}

type source int

const (
	fromSoloist source = iota
	fromPhone
)

// sources keeps one music source at a time: Spotify through Soloist, or the
// phone over Bluetooth. Whichever starts playing pauses the other; the
// transport commands go to the one that played last (Soloist until the phone
// has played). Its methods are safe for concurrent use: it is called from
// Soloist's event goroutine, Bluetooth's and the daemon's.
type sources struct {
	sol  soloistCtl
	keys func(code int) error // a media key to the phone
	// onPlayback gets the playback of both: "playing" while either plays
	// (a phone paused for the assistant counts, as ducked Spotify plays on),
	// else the status of the last source to report. It is called with the
	// lock held, to keep the order, and must not block.
	onPlayback func(status string)

	mu        sync.Mutex
	solStatus string // Soloist's status; buffering keeps the previous one
	phone     bool   // the phone plays
	last      source // where the commands go
	lastSaid  source // the last source to report, for the combined status
	ducked    bool   // the phone is paused for the assistant, by us
	queue     []func()
	draining  bool
}

func (s *sources) solPlaying() bool { return s.solStatus == "playing" }

// Soloist takes a Soloist playback status: playing, paused, stopped;
// buffering (track changes, seeks) and anything else change nothing.
func (s *sources) Soloist(status string) {
	switch status {
	case "playing", "paused", "stopped":
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	started := status == "playing" && !s.solPlaying()
	s.solStatus = status
	s.lastSaid = fromSoloist
	if started {
		s.last = fromSoloist
		s.ducked = false // Spotify took over: the phone stays paused
		if s.phone {
			s.goLocked(func() { s.key(keyPause) })
		}
	}
	s.reportLocked()
}

// Phone takes the phone's playback (bt.Manager.OnPlaying).
func (s *sources) Phone(playing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	started := playing && !s.phone
	s.phone = playing
	s.lastSaid = fromPhone
	if started {
		s.last = fromPhone
		if s.solPlaying() {
			s.goLocked(func() {
				if err := s.sol.Pause(); err != nil {
					log.Printf("sources: pause Spotify for the phone: %v", err)
				}
			})
		}
	}
	s.reportLocked()
}

func (s *sources) reportLocked() {
	if s.onPlayback == nil {
		return
	}
	st := s.solStatus
	switch {
	case s.phone || s.ducked || s.solPlaying():
		st = "playing"
	case s.lastSaid == fromPhone:
		st = "paused"
	}
	s.onPlayback(st)
}

// Playing tells whether either source plays.
func (s *sources) Playing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phone || s.solPlaying()
}

func (s *sources) current() source {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Pause, Play, Next and Prev go to the current source (daemon.Actuator).
func (s *sources) Pause() error { return s.command(keyPause, s.sol.Pause) }
func (s *sources) Play() error  { return s.command(keyPlay, s.sol.Play) }
func (s *sources) Next() error  { return s.command(keyNext, s.sol.Next) }
func (s *sources) Prev() error  { return s.command(keyPrev, s.sol.Prev) }

func (s *sources) command(code int, sol func() error) error {
	if s.current() == fromPhone {
		return s.keys(code)
	}
	return sol()
}

// Duck pauses a playing phone while the assistant listens or speaks (f < 1)
// and starts it again at f == 1, only if it was us who paused it. Spotify's
// ducking is the gain (output.duck), not this.
func (s *sources) Duck(f float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case f < 1 && s.phone && !s.ducked:
		s.ducked = true
		s.goLocked(func() { s.key(keyPause) })
	case f >= 1 && s.ducked:
		s.ducked = false
		s.goLocked(func() { s.key(keyPlay) })
	}
}

func (s *sources) key(code int) {
	if err := s.keys(code); err != nil {
		log.Printf("sources: media key %d: %v", code, err)
	}
}

// goLocked runs f in the background, after the ones queued before it: a key
// is an exec and Soloist a network call, neither may hold up the event
// goroutines, and a pause must not overtake the play queued before it.
func (s *sources) goLocked(f func()) {
	s.queue = append(s.queue, f)
	if s.draining {
		return
	}
	s.draining = true
	go s.drain()
}

func (s *sources) drain() {
	for {
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.draining = false
			s.mu.Unlock()
			return
		}
		f := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()
		f()
	}
}

// idle tells whether nothing is queued or running (for tests).
func (s *sources) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.draining
}

// inputKey sends a media key through Android's input service; voiced runs as
// root.
func inputKey(code int) error {
	out, err := exec.Command("input", "keyevent", strconv.Itoa(code)).CombinedOutput()
	if err != nil && len(out) > 0 {
		log.Printf("input keyevent %d: %s", code, out)
	}
	return err
}

// connectPhone feeds the phone's playback and volume from bm into src and vol;
// a nil bm (no Bluetooth) leaves src with Soloist alone.
func connectPhone(bm *bt.Manager, src *sources, vol *volume.Sync) {
	if bm == nil {
		return
	}
	bm.OnPlaying = func(_ string, playing bool) { src.Phone(playing) }
	bm.OnVolume = func(v int) {
		if err := vol.Set(v); err != nil {
			log.Printf("volume from the phone: %v", err)
		}
	}
}
