package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"voice/internal/wav"
)

type playRec struct {
	rate int
	n    int
}

// fakePlayer records plays; with block set, Play waits for ctx.
type fakePlayer struct {
	mu        sync.Mutex
	plays     []playRec
	cancelled int
	block     bool
	started   chan struct{}
}

func (f *fakePlayer) Play(ctx context.Context, pcm []int16, rate int) error {
	f.mu.Lock()
	f.plays = append(f.plays, playRec{rate, len(pcm)})
	f.mu.Unlock()
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.block {
		<-ctx.Done()
		f.mu.Lock()
		f.cancelled++
		f.mu.Unlock()
		return ctx.Err()
	}
	return nil
}

func (f *fakePlayer) got() []playRec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]playRec(nil), f.plays...)
}

func btSounds(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bluetooth"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		p := filepath.Join(dir, "bluetooth", n)
		if filepath.Ext(n) == ".wav" {
			if err := wav.WriteFile(p, make([]int16, 10*(i+1)), 16000); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, silentMP3(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// silentMP3 is MPEG-1 layer III silence made here: no firmware sound in the repository.
func silentMP3() []byte {
	var b []byte
	for range 4 {
		frame := make([]byte, 417)
		copy(frame, []byte{0xFF, 0xFB, 0x90, 0x00})
		b = append(b, frame...)
	}
	return b
}

func TestBTSayPlaysJingleThenPhrase(t *testing.T) {
	dir := btSounds(t, "bluetooth_turning_on_jingle.wav", "bluetooth_turning_on.mp3", "bluetooth_turning_off_jingle.wav")
	p := &fakePlayer{}
	s := newBTSay(dir, p)
	s.Say(true)
	s.Wait()
	g := p.got()
	if len(g) != 2 || g[0] != (playRec{16000, 10}) || g[1].rate != 44100 {
		t.Fatalf("plays %+v", g)
	}
	// "off" has the jingle only: the missing phrase is skipped.
	s.Say(false)
	s.Wait()
	if g := p.got(); len(g) != 3 || g[2].n != 30 {
		t.Fatalf("plays %+v", g)
	}
}

func TestBTSayMissingAndBrokenAreSkipped(t *testing.T) {
	dir := btSounds(t)
	if err := os.MkdirAll(filepath.Join(dir, "bluetooth"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "bluetooth", "bluetooth_turning_on_jingle.wav"), []byte("junk"), 0o644)
	p := &fakePlayer{}
	s := newBTSay(dir, p)
	s.Say(true)
	s.Wait()
	if g := p.got(); len(g) != 0 {
		t.Fatalf("plays %+v", g)
	}
	newBTSay(dir, nil).Say(true) // no speaker: nothing, no panic
}

func TestBTSayDoesNotBlockAndNewerCancelsOlder(t *testing.T) {
	dir := btSounds(t, "bluetooth_turning_on_jingle.wav", "bluetooth_turning_off_jingle.wav")
	p := &fakePlayer{block: true, started: make(chan struct{}, 4)}
	s := newBTSay(dir, p)
	done := make(chan struct{})
	go func() { s.Say(true); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Say blocks")
	}
	<-p.started
	s.Say(false) // cancels the "on" sound, then plays its own
	select {
	case <-p.started:
	case <-time.After(time.Second):
		t.Fatal("second sound never started")
	}
	p.mu.Lock()
	c := p.cancelled
	p.mu.Unlock()
	if c != 1 {
		t.Fatalf("cancelled %d", c)
	}
	s.Close()
	s.Wait()
}
