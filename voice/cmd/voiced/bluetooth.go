package main

import (
	"context"
	"log"
	"time"

	"voice/internal/bt"
)

// btListenRetry is how long listenBT waits after the event port failed.
var btListenRetry = 5 * time.Second

// listenBT takes the event app's connection for as long as ctx lasts. A failed
// listen (the port busy, say) is logged and tried again; it is never fatal.
func listenBT(ctx context.Context, addr string, on func(bt.Event)) {
	logged := func(e bt.Event) {
		switch e.E {
		case "hello":
			log.Printf("bt: event app connected")
		case "a2dp":
			log.Printf("bt: a2dp %s %s", e.State, e.Addr)
		}
		on(e)
	}
	for ctx.Err() == nil {
		err := bt.Listen(ctx, addr, logged)
		if ctx.Err() != nil {
			return
		}
		log.Printf("bt: events on %s: %v", addr, err)
		select {
		case <-ctx.Done():
		case <-time.After(btListenRetry):
		}
	}
}
