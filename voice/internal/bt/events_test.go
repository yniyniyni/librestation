package bt

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"
)

type events struct {
	mu sync.Mutex
	es []Event
}

func (e *events) add(ev Event) { e.mu.Lock(); e.es = append(e.es, ev); e.mu.Unlock() }

func (e *events) get() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Event(nil), e.es...)
}

func startServe(t *testing.T) (*events, string, chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := &events{}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, got.add) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("serve did not return")
		}
	})
	return got, ln.Addr().String(), done
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestListenParsesLines(t *testing.T) {
	got, addr, _ := startServe(t)
	c := dial(t, addr)
	fmt.Fprint(c, `{"e":"hello"}`+"\n"+`{"e":"a2dp","addr":"AA:BB:CC:DD:EE:FF","name":"Pixel 8","state":"connected"}`+"\r\n"+
		"not json\n\n"+`{"e":"volume","v":64}`+"\n"+`{"e":"pair","addr":"AA:BB:CC:DD:EE:FF","variant":-1}`+"\n")
	waitFor(t, "events", func() bool { return len(got.get()) == 4 })
	es := got.get()
	want := []Event{
		{E: "hello"},
		{E: "a2dp", Addr: "AA:BB:CC:DD:EE:FF", Name: "Pixel 8", State: "connected"},
		{E: "volume", V: 64},
		{E: "pair", Addr: "AA:BB:CC:DD:EE:FF", Variant: -1},
	}
	for i := range want {
		if es[i] != want[i] {
			t.Errorf("event %d %+v, want %+v", i, es[i], want[i])
		}
	}
}

func TestListenReconnect(t *testing.T) {
	got, addr, _ := startServe(t)
	c := dial(t, addr)
	fmt.Fprintln(c, `{"e":"hello"}`)
	waitFor(t, "first", func() bool { return len(got.get()) == 1 })
	c.Close()
	c = dial(t, addr)
	fmt.Fprintln(c, `{"e":"play","addr":"x","playing":true}`)
	waitFor(t, "after reconnect", func() bool { return len(got.get()) == 2 })

	// A new connection replaces one still open: the old one is closed.
	c2 := dial(t, addr)
	fmt.Fprintln(c2, `{"e":"volume","v":1}`)
	waitFor(t, "replacement", func() bool { return len(got.get()) == 3 })
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Error("old connection still open")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Error("old connection not closed")
	}
}

func TestListenFailsOnBusyAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := Listen(context.Background(), ln.Addr().String(), func(Event) {}); err == nil {
		t.Error("Listen on a busy address returned nil")
	}
}
