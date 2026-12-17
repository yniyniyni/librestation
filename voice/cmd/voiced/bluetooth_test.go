package main

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"voice/internal/bt"
)

func TestListenBTRetriesBusyPort(t *testing.T) {
	old := btListenRetry
	btListenRetry = 20 * time.Millisecond
	defer func() { btListenRetry = old }()

	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := busy.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan bt.Event, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		listenBT(ctx, addr, func(e bt.Event) { got <- e })
	}()
	time.Sleep(50 * time.Millisecond) // a few failed tries
	busy.Close()

	var c net.Conn
	for i := 0; i < 100; i++ {
		// The busy listener is gone; dialing may still hit the gap before
		// listenBT's next try, which then refuses.
		if c, err = net.Dial("tcp", addr); err == nil {
			if _, err = fmt.Fprintln(c, `{"e":"hello"}`); err == nil {
				select {
				case e := <-got:
					if e.E != "hello" {
						t.Fatalf("event %+v", e)
					}
					c.Close()
					cancel()
					<-done
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
			c.Close()
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	t.Fatal("listenBT never took the port after it was freed")
}

func TestListenBTEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		listenBT(ctx, "127.0.0.1:0", func(bt.Event) {})
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("listenBT did not return after ctx ended")
	}
}
