package main

import (
	"fmt"
	"log"
	"sync"
	"time"

	"voice/internal/bt"
	"voice/internal/volume"
)

// Media key codes (KeyEvent): what the Bluetooth stack sends on to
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
	fromAirPlay
)

// airplayCtl is the session/transport part of airplay.Manager.
type airplayCtl interface {
	Pause() error
	Play() error
	Next() error
	Prev() error
	Disconnect() error
}

// resumeWait is how long a resume sent to the phone counts as playing while
// the phone has not answered it.
var resumeWait = 5 * time.Second

// sources keeps one music source at a time: Spotify through Soloist, or the
// phone over Bluetooth. Whichever starts playing pauses the other; the
// transport commands go to the one that played last (Soloist until the phone
// has played, and again once it has gone). Its methods are safe for concurrent
// use: it is called from Soloist's event goroutine, Bluetooth's and the
// daemon's.
type sources struct {
	sol  soloistCtl
	keys func(code int) error // a media key to the phone
	air  airplayCtl
	// onPlayback gets the playback of all sources: "playing" while any plays
	// (a phone paused for the assistant counts, as ducked Spotify/AirPlay play on),
	// else the status of the last source to report. It is called with the
	// lock held, to keep the order, and must not block.
	onPlayback func(status string)

	mu         sync.Mutex
	solStatus  string // Soloist's status; buffering keeps the previous one
	phone      bool   // the phone plays
	airActive  bool   // an AirPlay session is open
	airPlaying bool   // AirPlay is playing
	last       source // where the commands go
	lastSaid   source // the last source to report, for the combined status
	ducked     bool   // the phone is paused for the assistant, by us
	resuming   int    // >0: the duck's resume is on its way to the phone (its number)
	resumes    int
	queue      []func()
	draining   bool
}

func (s *sources) solPlaying() bool { return s.solStatus == "playing" }

// phoneOnLocked: the phone plays, or will again as soon as our resume lands.
func (s *sources) phoneOnLocked() bool { return s.phone || s.resuming > 0 }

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
		pause := s.phoneOnLocked()
		dropAir := s.air != nil && (s.airPlaying || s.airActive)
		s.ducked, s.resuming = false, 0 // Spotify took over: the phone stays paused
		s.airPlaying, s.airActive = false, false
		if pause {
			s.goLocked(func() { s.key(keyPause) })
		}
		if dropAir {
			s.goLocked(s.dropAirPlay)
		}
	}
	s.reportLocked()
}

// Phone takes the phone's playback (bt.Manager.OnPlaying). Any report answers
// a resume on its way.
func (s *sources) Phone(playing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	started := playing && !s.phone
	s.phone = playing
	s.resuming = 0
	s.lastSaid = fromPhone
	if started {
		s.last = fromPhone
		dropAir := s.air != nil && (s.airPlaying || s.airActive)
		s.airPlaying, s.airActive = false, false
		if s.solPlaying() {
			s.goLocked(func() {
				if err := s.sol.Pause(); err != nil {
					log.Printf("sources: pause Spotify for the phone: %v", err)
				}
			})
		}
		if dropAir {
			s.goLocked(s.dropAirPlay)
		}
	}
	s.reportLocked()
}

// PhoneGone takes the phone going away (no device connected): the commands go
// to Spotify again and nothing of the phone is left to resume.
func (s *sources) PhoneGone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != fromPhone && !s.phone && !s.ducked && s.resuming == 0 {
		return
	}
	s.last = fromSoloist
	s.phone, s.ducked, s.resuming = false, false, 0
	s.reportLocked()
}

// AirPlayActive tracks whether an AirPlay session is connected.
func (s *sources) AirPlayActive(active bool) {
	s.mu.Lock()
	s.airActive = active
	s.mu.Unlock()
	if !active {
		s.AirPlayGone()
	}
}

// AirPlay takes AirPlay playback changes. Starting AirPlay pauses Spotify and
// any playing Bluetooth phone.
func (s *sources) AirPlay(playing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	started := playing && !s.airPlaying
	s.airPlaying = playing
	if playing {
		s.airActive = true
	}
	s.lastSaid = fromAirPlay
	if started {
		s.last = fromAirPlay
		pausePhone := s.phoneOnLocked()
		s.ducked, s.resuming = false, 0
		if s.solPlaying() {
			s.goLocked(func() {
				if err := s.sol.Pause(); err != nil {
					log.Printf("sources: pause Spotify for AirPlay: %v", err)
				}
			})
		}
		if pausePhone {
			s.goLocked(func() { s.key(keyPause) })
		}
	}
	s.reportLocked()
}

// AirPlayGone clears an ended AirPlay session and returns command routing to
// the phone (if playing) or Spotify.
func (s *sources) AirPlayGone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != fromAirPlay && !s.airActive && !s.airPlaying {
		return
	}
	s.airActive = false
	s.airPlaying = false
	if s.last == fromAirPlay {
		if s.phoneOnLocked() {
			s.last = fromPhone
		} else {
			s.last = fromSoloist
		}
	}
	s.reportLocked()
}

func (s *sources) dropAirPlay() {
	if s.air == nil {
		return
	}
	if err := s.air.Disconnect(); err != nil {
		log.Printf("sources: drop AirPlay session: %v", err)
	}
}

func (s *sources) reportLocked() {
	if s.onPlayback == nil {
		return
	}
	st := s.solStatus
	switch {
	case s.phoneOnLocked() || s.ducked || s.solPlaying() || s.airPlaying:
		st = "playing"
	case s.lastSaid == fromPhone || s.lastSaid == fromAirPlay:
		st = "paused"
	}
	s.onPlayback(st)
}

// Playing tells whether any source plays; a resume on its way to the phone
// counts.
func (s *sources) Playing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phoneOnLocked() || s.solPlaying() || s.airPlaying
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

// command runs after what is queued before it, so it cannot overtake a key
// sent in the background, and returns its error. A command to the phone is the
// user's: it ends our duck pause, and Duck(1) will not undo it.
func (s *sources) command(code int, sol func() error) error {
	done := make(chan error, 1)
	s.mu.Lock()
	switch s.last {
	case fromPhone:
		if s.ducked || s.resuming > 0 {
			s.ducked, s.resuming = false, 0
			s.reportLocked()
		}
		s.goLocked(func() { done <- s.keys(code) })
	case fromAirPlay:
		if s.air == nil {
			s.goLocked(func() { done <- sol() })
		} else {
			var fn func() error
			switch code {
			case keyPause:
				fn = s.air.Pause
			case keyPlay:
				fn = s.air.Play
			case keyNext:
				fn = s.air.Next
			case keyPrev:
				fn = s.air.Prev
			default:
				fn = sol
			}
			s.goLocked(func() { done <- fn() })
		}
	default:
		s.goLocked(func() { done <- sol() })
	}
	s.mu.Unlock()
	return <-done
}

// Duck pauses a playing phone while the assistant listens or speaks (f < 1)
// and starts it again at f == 1, only if it was us who paused it. Spotify's
// ducking is the gain (output.duck), not this.
func (s *sources) Duck(f float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case f < 1 && s.phone && !s.ducked:
		s.ducked, s.resuming = true, 0
		s.goLocked(func() { s.key(keyPause) })
	case f >= 1 && s.ducked:
		s.ducked = false
		s.resumes++
		n := s.resumes
		s.resuming = n
		s.goLocked(func() { s.key(keyPlay) })
		time.AfterFunc(resumeWait, func() { s.resumeRanOut(n) })
	default:
		return
	}
	s.reportLocked()
}

// resumeRanOut ends resume n if the phone never answered it.
func (s *sources) resumeRanOut(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.resuming == n {
		s.resuming = 0
		s.reportLocked()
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

// helperKeys sends media commands through the root Bluetooth helper, which controls
// the A2DP sink MediaSession directly (bare input keyevent is dropped when Media button session is null).
func helperKeys(c bt.Ctl) func(code int) error {
	return func(code int) error {
		r, err := c.Do(fmt.Sprintf("key %d", code))
		if err != nil {
			return err
		}
		if !r.OK {
			return fmt.Errorf("media key %d: %s", code, r.Error)
		}
		return nil
	}
}

// noKeys is the keys seam when there is no helper (no Bluetooth).
func noKeys(code int) error { return fmt.Errorf("media key %d: no Bluetooth helper", code) }

// connectPhone feeds bm into src and vol: the phone's playback, its volume,
// and its going away (no device connected left). It sets bm's OnPlaying,
// OnVolume and OnChange; onChange (may be nil) is the rest of OnChange, the
// panel's, and runs after the check. Set no OnChange of your own after this:
// pass it here. A nil bm (no Bluetooth) leaves src with Soloist alone.
func connectPhone(bm *bt.Manager, src *sources, vol *volume.Sync, onChange func()) {
	if bm == nil {
		return
	}
	bm.OnPlaying = func(_ string, playing bool) { src.Phone(playing) }
	bm.OnVolume = func(v int) {
		if err := vol.Set(v); err != nil {
			log.Printf("volume from the phone: %v", err)
		}
	}
	bm.OnChange = func() {
		if !anyConnected(bm.State().Devices) {
			src.PhoneGone()
		}
		if onChange != nil {
			onChange()
		}
	}
}

func anyConnected(ds []bt.Device) bool {
	for _, d := range ds {
		if d.Connected {
			return true
		}
	}
	return false
}
