package main

import (
	"context"
	"log"
	"path/filepath"
	"sync"

	"voice/internal/alarms"
)

// soundPlayer is the speaker as btSay uses it.
type soundPlayer interface {
	Play(ctx context.Context, pcm []int16, rate int) error
}

// btSay plays the stock sounds of Bluetooth turning on and off: the firmware's
// jingle, then its spoken phrase, from <sounds>/bluetooth/. A file that is
// missing or broken is skipped with a log line; it is never fatal.
type btSay struct {
	dir string
	spk soundPlayer

	mu     sync.Mutex
	cancel context.CancelFunc
	last   chan struct{} // closed when the newest sound has ended
	wg     sync.WaitGroup
}

// newBTSay reads <sounds>/bluetooth/; spk nil = silent.
func newBTSay(sounds string, spk soundPlayer) *btSay {
	return &btSay{dir: filepath.Join(sounds, "bluetooth"), spk: spk}
}

// Say plays the sound for Bluetooth turning on or off. It returns at once
// (callers are bt's callbacks); a sound still playing is cut short by the newer
// one, which starts when the older has stopped.
func (s *btSay) Say(on bool) {
	if s == nil || s.spk == nil {
		return
	}
	word := "off"
	if on {
		word = "on"
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	prev := s.last
	s.cancel, s.last = cancel, done
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer close(done)
		defer cancel()
		if prev != nil {
			<-prev
		}
		for _, name := range []string{"bluetooth_turning_" + word + "_jingle.wav", "bluetooth_turning_" + word + ".mp3"} {
			if ctx.Err() != nil {
				return
			}
			pcm, rate, err := alarms.DecodeFile(filepath.Join(s.dir, name))
			if err != nil {
				log.Printf("bluetooth sound %s skipped: %v", name, err)
				continue
			}
			if err := s.spk.Play(ctx, pcm, rate); err != nil {
				if ctx.Err() == nil {
					log.Printf("bluetooth sound %s: %v", name, err)
				}
				return
			}
		}
	}()
}

// Close cuts the sound short.
func (s *btSay) Close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
}

// Wait returns when no sound is playing.
func (s *btSay) Wait() { s.wg.Wait() }
