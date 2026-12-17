package airplay

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	dbusDest        = "org.gnome.ShairportSync"
	dbusPath        = dbus.ObjectPath("/org/gnome/ShairportSync")
	ifaceMain       = "org.gnome.ShairportSync"
	ifaceRemote     = "org.gnome.ShairportSync.RemoteControl"
	ifaceProperties = "org.freedesktop.DBus.Properties"
)

// BusEvent holds changed AirPlay properties observed on D-Bus.
type BusEvent struct {
	Active      *bool
	PlayerState *string
	ClientName  *string
	Track       *string
	VolumeDB    *float64
}

// Bus talks to shairport-sync over D-Bus.
type Bus interface {
	Watch(ctx context.Context, onEvent func(BusEvent), onReady func(BusEvent)) error
	Call(iface, method string, args ...any) error
}

// DBusClient connects to the chroot system D-Bus unix socket.
type DBusClient struct {
	sockPath string

	mu   sync.Mutex
	conn *dbus.Conn
}

// NewDBusClient returns a client that dials unix:path=sockPath.
func NewDBusClient(sockPath string) *DBusClient {
	return &DBusClient{sockPath: sockPath}
}

// Watch keeps a D-Bus subscription alive until ctx ends, retrying every 2s on
// socket/bus errors.
func (c *DBusClient) Watch(ctx context.Context, onEvent func(BusEvent), onReady func(BusEvent)) error {
	logged := ""
	for ctx.Err() == nil {
		err := c.watchOnce(ctx, onEvent, onReady)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && err.Error() != logged {
			logged = err.Error()
			log.Printf("airplay: dbus: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return ctx.Err()
}

func (c *DBusClient) watchOnce(ctx context.Context, onEvent func(BusEvent), onReady func(BusEvent)) error {
	conn, err := dbus.Dial("unix:path=" + c.sockPath)
	if err != nil {
		return err
	}
	defer func() {
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
		conn.Close()
	}()
	if err := conn.Auth(nil); err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	if err := conn.Hello(); err != nil {
		return fmt.Errorf("hello: %w", err)
	}

	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()

	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(ifaceProperties),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchObjectPath(dbusPath),
	); err != nil {
		return err
	}
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, dbusDest),
	); err != nil {
		return err
	}

	ch := make(chan *dbus.Signal, 32)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)

	if hasOwner(conn) && onReady != nil {
		if ev, ok := readAll(conn); ok {
			onReady(ev)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case sig, ok := <-ch:
			if !ok {
				return fmt.Errorf("signal channel closed")
			}
			switch sig.Name {
			case ifaceProperties + ".PropertiesChanged":
				if len(sig.Body) < 2 {
					continue
				}
				iface, _ := sig.Body[0].(string)
				props, _ := sig.Body[1].(map[string]dbus.Variant)
				if iface == "" || len(props) == 0 {
					continue
				}
				if ev, ok := parseProps(iface, props); ok && onEvent != nil {
					onEvent(ev)
				}
			case "org.freedesktop.DBus.NameOwnerChanged":
				if len(sig.Body) < 3 {
					continue
				}
				name, _ := sig.Body[0].(string)
				newOwner, _ := sig.Body[2].(string)
				if name != dbusDest {
					continue
				}
				if newOwner != "" {
					if ev, ok := readAll(conn); ok && onReady != nil {
						onReady(ev)
					}
				} else if onEvent != nil {
					f := false
					onEvent(BusEvent{Active: &f})
				}
			}
		}
	}
}

// Call invokes iface.method on org.gnome.ShairportSync.
func (c *DBusClient) Call(iface, method string, args ...any) error {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("dbus не подключён")
	}
	call := conn.Object(dbusDest, dbusPath).Call(iface+"."+method, 0, args...)
	return call.Err
}

func hasOwner(conn *dbus.Conn) bool {
	var has bool
	err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, dbusDest).Store(&has)
	return err == nil && has
}

func readAll(conn *dbus.Conn) (BusEvent, bool) {
	var out BusEvent
	var anyProp bool
	obj := conn.Object(dbusDest, dbusPath)
	for _, iface := range []string{ifaceMain, ifaceRemote} {
		var props map[string]dbus.Variant
		if err := obj.Call(ifaceProperties+".GetAll", 0, iface).Store(&props); err != nil {
			continue
		}
		ev, ok := parseProps(iface, props)
		if !ok {
			continue
		}
		anyProp = true
		if ev.Active != nil {
			out.Active = ev.Active
		}
		if ev.PlayerState != nil {
			out.PlayerState = ev.PlayerState
		}
		if ev.ClientName != nil {
			out.ClientName = ev.ClientName
		}
		if ev.Track != nil {
			out.Track = ev.Track
		}
		if ev.VolumeDB != nil {
			out.VolumeDB = ev.VolumeDB
		}
	}
	return out, anyProp
}

func parseProps(iface string, props map[string]dbus.Variant) (BusEvent, bool) {
	var ev BusEvent
	var ok bool
	switch iface {
	case ifaceMain:
		if v, exists := props["Active"]; exists {
			if b, is := v.Value().(bool); is {
				ev.Active = &b
				ok = true
			}
		}
		if v, exists := props["Volume"]; exists {
			if f, is := asFloat64(v.Value()); is {
				ev.VolumeDB = &f
				ok = true
			}
		}
	case ifaceRemote:
		if v, exists := props["PlayerState"]; exists {
			if s, is := v.Value().(string); is {
				ev.PlayerState = &s
				ok = true
			}
		}
		if v, exists := props["ClientName"]; exists {
			if s, is := v.Value().(string); is && s != "" {
				ev.ClientName = &s
				ok = true
			}
		}
		if ev.ClientName == nil {
			if v, exists := props["Client"]; exists {
				if s, is := v.Value().(string); is && s != "" {
					ev.ClientName = &s
					ok = true
				}
			}
		}
		if v, exists := props["AirplayVolume"]; exists {
			if f, is := asFloat64(v.Value()); is {
				ev.VolumeDB = &f
				ok = true
			}
		}
		if v, exists := props["Metadata"]; exists {
			if m, is := v.Value().(map[string]dbus.Variant); is {
				tr := formatTrack(m)
				ev.Track = &tr
				ok = true
			}
		}
	}
	return ev, ok
}

func asFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}

func formatTrack(meta map[string]dbus.Variant) string {
	title := metaString(meta["xesam:title"])
	artist := metaString(meta["xesam:artist"])
	switch {
	case artist != "" && title != "":
		return artist + " — " + title
	case title != "":
		return title
	default:
		return artist
	}
}

func metaString(v dbus.Variant) string {
	if v.Value() == nil {
		return ""
	}
	switch x := v.Value().(type) {
	case string:
		return strings.TrimSpace(x)
	case []string:
		var nonEmpty []string
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				nonEmpty = append(nonEmpty, s)
			}
		}
		return strings.Join(nonEmpty, ", ")
	}
	return ""
}
