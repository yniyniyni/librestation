package bt

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"net"
	"strings"
)

// Event is one line from the event app (org.librestation.bt).
type Event struct {
	E       string `json:"e"` // hello, a2dp, play, volume, pair
	Addr    string `json:"addr,omitempty"`
	Name    string `json:"name,omitempty"`
	State   string `json:"state,omitempty"` // a2dp: connected, disconnected
	Playing bool   `json:"playing,omitempty"`
	V       int    `json:"v,omitempty"`       // volume 0..127, -1 when missing
	Variant int    `json:"variant,omitempty"` // pair: -1 when missing
}

// Listen takes the event app's connection on addr (127.0.0.1:8782) and passes
// each line to on, one at a time. A new connection replaces the one before.
// It returns nil when ctx ends.
func Listen(ctx context.Context, addr string, on func(Event)) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return serve(ctx, ln, on)
}

func serve(ctx context.Context, ln net.Listener, on func(Event)) error {
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	defer ln.Close()
	var cur net.Conn
	var done chan struct{}
	defer func() {
		if cur != nil {
			cur.Close()
			<-done
		}
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if cur != nil {
			cur.Close()
			<-done
		}
		cur, done = c, make(chan struct{})
		go read(c, on, done)
	}
}

func read(c net.Conn, on func(Event), done chan struct{}) {
	defer close(done)
	s := bufio.NewScanner(c)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			log.Printf("bt: event %q: %v", line, err)
			continue
		}
		on(e)
	}
}
