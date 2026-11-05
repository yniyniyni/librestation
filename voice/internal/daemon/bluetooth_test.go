package daemon

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"voice/internal/bt"
)

func btServer(t *testing.T) (string, *fakeBT, *Daemon) {
	t.Helper()
	d, _ := newTest(t, &fakeAct{}, "", false)
	b := &fakeBT{st: bt.State{On: true, Name: "LibreStation",
		Devices: []bt.Device{{Addr: "AA:BB:CC:DD:EE:FF", Name: "Телефон", Connected: true, Playing: true}}}}
	d.opt.Bluetooth = b
	return apiServer(t, d).URL + apiBase, b, d
}

func TestBluetoothGet(t *testing.T) {
	url, b, _ := btServer(t)
	b.st.VisibleUntil = time.Now().Add(time.Minute).Truncate(time.Second)
	b.st.Visible = true
	r := call(t, "GET", url+"/bluetooth", "")
	wantStatus(t, r, 200)
	var got bt.State
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.On || !got.Visible || got.Name != "LibreStation" || len(got.Devices) != 1 || !got.Devices[0].Playing || !got.VisibleUntil.Equal(b.st.VisibleUntil) {
		t.Fatalf("%+v", got)
	}
	// /state carries the same picture.
	r = call(t, "GET", url+"/state", "")
	var s struct {
		Bluetooth *bt.State `json:"bluetooth"`
	}
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || s.Bluetooth == nil || s.Bluetooth.Name != "LibreStation" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestBluetoothPatchOnOff(t *testing.T) {
	url, b, _ := btServer(t)
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `{"on":false}`), 200)
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `{"on":true}`), 200)
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `{"on":true,"name":"  Кухня "}`), 200)
	want := []string{"off", "on(false)", "on(false)", "name(Кухня)"}
	if g := b.got(); !slices.Equal(g, want) {
		t.Fatalf("calls %v, want %v", g, want)
	}
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `{}`), 400)
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `nope`), 400)
}

func TestBluetoothPatchNameValidates(t *testing.T) {
	url, b, _ := btServer(t)
	for _, name := range []string{"", "   ", strings.Repeat("я", 65), "a\\u0007b", "a\\nb"} {
		r := call(t, "PATCH", url+"/bluetooth", `{"on":false,"name":"`+name+`"}`)
		wantStatus(t, r, 400)
		var e struct{ Error struct{ Message string } }
		json.NewDecoder(r.Body).Decode(&e)
		if e.Error.Message == "" || !strings.ContainsAny(e.Error.Message, "аеиоуя") {
			t.Errorf("name %q: message %q is not Russian", name, e.Error.Message)
		}
	}
	if g := b.got(); len(g) != 0 {
		t.Fatalf("a bad name must change nothing: %v", g)
	}
	wantStatus(t, call(t, "PATCH", url+"/bluetooth", `{"name":"`+strings.Repeat("я", 64)+`"}`), 200)
}

func TestBluetoothVisible(t *testing.T) {
	url, b, _ := btServer(t)
	wantStatus(t, call(t, "POST", url+"/bluetooth/visible", ""), 200)
	if g := b.got(); !slices.Equal(g, []string{"visible"}) {
		t.Fatalf("calls %v", g)
	}
}

func TestBluetoothForget(t *testing.T) {
	url, b, _ := btServer(t)
	wantStatus(t, call(t, "DELETE", url+"/bluetooth/devices/aa:bb:cc:dd:ee:ff", ""), 200)
	wantStatus(t, call(t, "DELETE", url+"/bluetooth/devices/nonsense", ""), 400)
	wantStatus(t, call(t, "DELETE", url+"/bluetooth/devices/AA:BB:CC:DD:EE", ""), 400)
	wantStatus(t, call(t, "DELETE", url+"/bluetooth/devices/GG:BB:CC:DD:EE:FF", ""), 400)
	if g := b.got(); !slices.Equal(g, []string{"forget(AA:BB:CC:DD:EE:FF)"}) {
		t.Fatalf("calls %v", g)
	}
}

func TestBluetoothNotAvailable(t *testing.T) {
	d, _ := newTest(t, &fakeAct{}, "", false)
	url := apiServer(t, d).URL + apiBase
	for _, c := range [][2]string{{"GET", "/bluetooth"}, {"PATCH", "/bluetooth"}, {"POST", "/bluetooth/visible"}, {"DELETE", "/bluetooth/devices/AA:BB:CC:DD:EE:FF"}} {
		r := call(t, c[0], url+c[1], `{"on":true}`)
		wantStatus(t, r, 404)
		var e struct{ Error struct{ Message string } }
		json.NewDecoder(r.Body).Decode(&e)
		if e.Error.Message != "Bluetooth недоступен" {
			t.Errorf("%v: %q", c, e.Error.Message)
		}
	}
	r := call(t, "GET", url+"/state", "")
	var s map[string]json.RawMessage
	json.NewDecoder(r.Body).Decode(&s)
	if string(s["bluetooth"]) != "null" {
		t.Errorf("state bluetooth %s, want null", s["bluetooth"])
	}
}

func TestBluetoothChangedWakesEvents(t *testing.T) {
	_, _, d := btServer(t)
	d.BluetoothChanged() // must not block or panic
}
