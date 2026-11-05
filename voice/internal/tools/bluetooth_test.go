package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"voice/internal/bt"
)

type fakeBluetooth struct {
	calls []string
	st    bt.State
	err   error
}

func (f *fakeBluetooth) TurnOn(visible bool) error {
	f.calls = append(f.calls, fmt.Sprintf("on(%v)", visible))
	f.st.On, f.st.Visible = true, visible
	return f.err
}
func (f *fakeBluetooth) TurnOff() error {
	f.calls = append(f.calls, "off")
	f.st.On, f.st.Visible = false, false
	return f.err
}
func (f *fakeBluetooth) State() bt.State { return f.st }

func TestBluetoothToolOn(t *testing.T) {
	f := &fakeBluetooth{st: bt.State{Name: "LibreStation"}}
	r, err := Bluetooth{B: f}.Run(context.Background(), map[string]any{"action": "on"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0] != "on(true)" {
		t.Fatalf("calls %v", f.calls)
	}
	if s, _ := r["result"].(string); !strings.Contains(s, "LibreStation") {
		t.Fatalf("result %v", r)
	}
}

func TestBluetoothToolOff(t *testing.T) {
	f := &fakeBluetooth{st: bt.State{On: true, Name: "LibreStation"}}
	r, err := Bluetooth{B: f}.Run(context.Background(), map[string]any{"action": "off"})
	if err != nil || len(f.calls) != 1 || f.calls[0] != "off" {
		t.Fatalf("calls %v, err %v", f.calls, err)
	}
	if s, _ := r["result"].(string); !strings.Contains(s, "выключен") {
		t.Fatalf("result %v", r)
	}
}

func TestBluetoothToolStatus(t *testing.T) {
	f := &fakeBluetooth{st: bt.State{On: true, Name: "LibreStation", Devices: []bt.Device{
		{Addr: "AA:BB:CC:DD:EE:01", Name: "Pixel 9", Connected: true, Playing: true},
		{Addr: "AA:BB:CC:DD:EE:02", Name: "iPad"},
	}}}
	r, err := Bluetooth{B: f}.Run(context.Background(), map[string]any{"action": "status"})
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r["result"].(string)
	if !strings.Contains(s, "Pixel 9") || strings.Contains(s, "iPad") || len(f.calls) != 0 {
		t.Fatalf("result %q, calls %v", s, f.calls)
	}
	f.st = bt.State{}
	r, _ = Bluetooth{B: f}.Run(context.Background(), map[string]any{"action": "status"})
	if s, _ := r["result"].(string); !strings.Contains(s, "выключен") {
		t.Fatalf("off status %q", s)
	}
}

func TestBluetoothToolBadAction(t *testing.T) {
	f := &fakeBluetooth{}
	if _, err := (Bluetooth{B: f}).Run(context.Background(), map[string]any{"action": "pair"}); err == nil {
		t.Fatal("no error")
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls %v", f.calls)
	}
}

func TestBluetoothToolErrorsAndNil(t *testing.T) {
	f := &fakeBluetooth{err: errors.New("Bluetooth недоступен")}
	if _, err := (Bluetooth{B: f}).Run(context.Background(), map[string]any{"action": "on"}); err == nil {
		t.Fatal("no error")
	}
	_, err := Bluetooth{}.Run(context.Background(), map[string]any{"action": "on"})
	if err == nil || !strings.Contains(err.Error(), "недоступен") {
		t.Fatalf("nil: %v", err)
	}
}

func TestBluetoothToolInAll(t *testing.T) {
	for _, tl := range All(Deps{}) {
		if tl.Decl().Name == "bluetooth" {
			return
		}
	}
	t.Fatal("bluetooth is not in All")
}
