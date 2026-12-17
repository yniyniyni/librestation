package daemon

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"voice/internal/airplay"
)

type fakeAirPlay struct {
	mu    sync.Mutex
	st    airplay.State
	calls []string
}

func (f *fakeAirPlay) TurnOn() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "on")
	f.st.On = true
	return nil
}

func (f *fakeAirPlay) TurnOff() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "off")
	f.st.On = false
	f.st.Active = false
	f.st.Playing = false
	return nil
}

func (f *fakeAirPlay) SetName(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "name("+name+")")
	f.st.Name = name
	return nil
}

func (f *fakeAirPlay) Disconnect() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "disconnect")
	f.st.Active = false
	f.st.Playing = false
	f.st.Client = ""
	f.st.Track = ""
	return nil
}

func (f *fakeAirPlay) State() airplay.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakeAirPlay) got() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func airplayServer(t *testing.T) (string, *fakeAirPlay, *Daemon) {
	t.Helper()
	d, _ := newTest(t, &fakeAct{}, "", false)
	a := &fakeAirPlay{st: airplay.State{
		On: true, Name: "LibreStation", Active: true, Playing: true,
		Client: "iPhone", Track: "Artist — Track",
	}}
	d.opt.AirPlay = a
	return apiServer(t, d).URL + apiBase, a, d
}

func TestAirPlayGetAndInfo(t *testing.T) {
	url, _, _ := airplayServer(t)
	r := call(t, "GET", url+"/airplay", "")
	wantStatus(t, r, 200)
	var got airplay.State
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.On || !got.Active || !got.Playing || got.Name != "LibreStation" || got.Client != "iPhone" || got.Track != "Artist — Track" {
		t.Fatalf("%+v", got)
	}

	r = call(t, "GET", url+"/info", "")
	var info struct {
		Features map[string]bool `json:"features"`
	}
	if err := json.NewDecoder(r.Body).Decode(&info); err != nil || !info.Features["airplay"] {
		t.Fatalf("info features = %+v, err=%v", info.Features, err)
	}

	r = call(t, "GET", url+"/state", "")
	var s struct {
		AirPlay *airplay.State `json:"airplay"`
	}
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil || s.AirPlay == nil || s.AirPlay.Name != "LibreStation" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestAirPlayPatchAndDisconnect(t *testing.T) {
	url, a, _ := airplayServer(t)
	wantStatus(t, call(t, "PATCH", url+"/airplay", `{"on":false}`), 200)
	wantStatus(t, call(t, "PATCH", url+"/airplay", `{"on":true}`), 200)
	wantStatus(t, call(t, "PATCH", url+"/airplay", `{"on":true,"name":"  Спальня "}`), 200)
	wantStatus(t, call(t, "POST", url+"/airplay/disconnect", ""), 200)
	want := []string{"off", "on", "on", "name(Спальня)", "disconnect"}
	if g := a.got(); !slices.Equal(g, want) {
		t.Fatalf("calls %v, want %v", g, want)
	}
	wantStatus(t, call(t, "PATCH", url+"/airplay", `{}`), 400)
	wantStatus(t, call(t, "PATCH", url+"/airplay", `nope`), 400)
}

func TestAirPlayPatchNameValidates(t *testing.T) {
	url, a, _ := airplayServer(t)
	for _, name := range []string{"", "   ", strings.Repeat("я", 65), "a\\u0007b", "a\\nb"} {
		r := call(t, "PATCH", url+"/airplay", `{"on":false,"name":"`+name+`"}`)
		wantStatus(t, r, 400)
	}
	if g := a.got(); len(g) != 0 {
		t.Fatalf("bad name changed state: %v", g)
	}
}

func TestAirPlayNotAvailable(t *testing.T) {
	d, _ := newTest(t, &fakeAct{}, "", false)
	url := apiServer(t, d).URL + apiBase
	for _, c := range [][2]string{{"GET", "/airplay"}, {"PATCH", "/airplay"}, {"POST", "/airplay/disconnect"}} {
		r := call(t, c[0], url+c[1], `{"on":true}`)
		wantStatus(t, r, 404)
		var e struct{ Error struct{ Message string } }
		json.NewDecoder(r.Body).Decode(&e)
		if e.Error.Message != "AirPlay недоступен" {
			t.Errorf("%v: %q", c, e.Error.Message)
		}
	}
	r := call(t, "GET", url+"/state", "")
	var s map[string]json.RawMessage
	json.NewDecoder(r.Body).Decode(&s)
	if string(s["airplay"]) != "null" {
		t.Errorf("state airplay %s, want null", s["airplay"])
	}
	r = call(t, "GET", url+"/info", "")
	var info struct {
		Features map[string]bool `json:"features"`
	}
	json.NewDecoder(r.Body).Decode(&info)
	if info.Features["airplay"] {
		t.Errorf("features.airplay = true, want false")
	}
}

func TestAirPlayChangedWakesEvents(t *testing.T) {
	_, _, d := airplayServer(t)
	d.AirPlayChanged()
}
