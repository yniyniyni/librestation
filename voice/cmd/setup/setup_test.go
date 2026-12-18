package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"voice/internal/adb"
)

func TestHostsOfSkipsOwnAddress(t *testing.T) {
	_, n, _ := net.ParseCIDR("192.168.1.10/16")
	n.IP = net.ParseIP("192.168.1.10")
	hs := hostsOf(n)
	if len(hs) != 253 || hs[0] != "192.168.1.1" || hs[252] != "192.168.1.254" {
		t.Fatalf("%d hosts, %s..%s", len(hs), hs[0], hs[len(hs)-1])
	}
	for _, h := range hs {
		if h == "192.168.1.10" {
			t.Fatal("own address scanned")
		}
	}
}

func TestFindRepoFromSubdir(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "voice", "cmd"), 0o755)
	os.WriteFile(filepath.Join(root, "voice", "deploy.sh"), nil, 0o644)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(filepath.Join(root, "voice", "cmd"))
	got, err := findRepo()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(root)
	if got, _ = filepath.EvalSymlinks(got); got != want {
		t.Fatalf("repo %s, want %s", got, want)
	}
}

func TestYandexAppsKeepPlatform(t *testing.T) {
	for _, p := range yandexApps {
		switch p {
		case "com.yandex.tv.services", "com.yandex.tv.services.platform", "com.yandex.tv.services.privileged",
			"com.yandex.server.SystemExtensionService", "com.yandex.tv.home", "com.yandex.tv.settings", "com.yandex.tv.setupwizard":
			t.Errorf("%s is something the system leans on", p)
		}
	}
}

func TestVLESSRealityConfig(t *testing.T) {
	b, err := vlessConfig("vless://11111111-2222-3333-4444-555555555555@example.org:443?type=tcp&security=reality&pbk=PUBKEY&fp=chrome&sni=www.example.com&sid=ab12&flow=xtls-rprx-vision&encryption=none#name")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Inbounds []struct {
			Port     int    `json:"port"`
			Listen   string `json:"listen"`
			Protocol string `json:"protocol"`
		} `json:"inbounds"`
		Outbounds []struct {
			Protocol string `json:"protocol"`
			Settings struct {
				Vnext []struct {
					Address string `json:"address"`
					Port    int    `json:"port"`
					Users   []struct {
						ID, Flow string
					} `json:"users"`
				} `json:"vnext"`
			} `json:"settings"`
			Stream struct {
				Network  string            `json:"network"`
				Security string            `json:"security"`
				Reality  map[string]string `json:"realitySettings"`
			} `json:"streamSettings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Inbounds) != 2 || cfg.Inbounds[0].Port != 1080 || cfg.Inbounds[1].Port != 1081 || cfg.Inbounds[0].Listen != "127.0.0.1" {
		t.Fatalf("inbounds %+v", cfg.Inbounds)
	}
	o := cfg.Outbounds[0]
	v := o.Settings.Vnext[0]
	if o.Protocol != "vless" || v.Address != "example.org" || v.Port != 443 || v.Users[0].ID != "11111111-2222-3333-4444-555555555555" || v.Users[0].Flow != "xtls-rprx-vision" {
		t.Fatalf("outbound %+v", o)
	}
	if o.Stream.Network != "tcp" || o.Stream.Security != "reality" || o.Stream.Reality["publicKey"] != "PUBKEY" || o.Stream.Reality["serverName"] != "www.example.com" || o.Stream.Reality["shortId"] != "ab12" {
		t.Fatalf("stream %+v", o.Stream)
	}
}

func TestVLESSRejects(t *testing.T) {
	for _, l := range []string{
		"vmess://abc", "vless://id@host?type=tcp", "vless://id@host:443?security=reality",
		"vless://id@host:443?type=kcp",
	} {
		if _, err := vlessConfig(l); err == nil {
			t.Errorf("%s accepted", l)
		}
	}
}

func TestCheckDigest(t *testing.T) {
	data := []byte("xray")
	good := "MD5= x\nSHA2-256= 0a6b3c3f6d5b4e43dfc4b2d8fd6a3b1bd4e2a1b2e4b6e0c3d7a1f1f6b0c9e2a1\n"
	if err := checkDigest(data, good); err == nil {
		t.Fatal("wrong digest accepted")
	}
	sum := sha256.Sum256(data)
	if err := checkDigest(data, "SHA2-256= "+hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if err := checkDigest(data, "MD5= x"); err == nil {
		t.Fatal("no sha256 accepted")
	}
}

func TestFindAnyAcrossChunks(t *testing.T) {
	data := make([]byte, 3<<20)
	key := []byte("sk-0123456789abcdef")
	copy(data[1<<20-5:], key) // straddles the first chunk boundary
	if got, err := findAny(bytes.NewReader(data), [][]byte{[]byte("absent-needle-xyz"), key}); err != nil || got != 1 {
		t.Fatalf("got %d, %v", got, err)
	}
	if got, _ := findAny(bytes.NewReader(data[:1<<20-5]), [][]byte{key}); got != -1 {
		t.Fatalf("false hit %d", got)
	}
}

func TestCredStringsFromXray(t *testing.T) {
	b, err := vlessConfig("vless://11111111-2222-3333-4444-555555555555@example.org:443?type=tcp&security=reality&pbk=PUBKEY&fp=chrome&sni=www.example.com&sid=ab12&flow=xtls-rprx-vision&encryption=none#name")
	if err != nil {
		t.Fatal(err)
	}
	var v any
	json.Unmarshal(b, &v)
	got := credStrings(v)
	if len(got) != 1 || got[0] != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("creds %q", got)
	}
}

// fakeDevice answers every adb call with out and a successful exit; a root
// script then reports whatever status out carries.
func fakeDevice(out string) *adb.Device {
	return &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "cat >/dev/null; printf '%s' \"$1\"", "sh", out)
	}}
}

func TestPKCEChallenge(t *testing.T) {
	// the example of RFC 7636, appendix B
	got := pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	if want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"; got != want {
		t.Fatalf("challenge %s, want %s", got, want)
	}
}

func TestSpotifyCallbackExtractsCode(t *testing.T) {
	get := func(query string) (int, string, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		type res struct {
			code string
			err  error
		}
		done := make(chan res, 1)
		go func() {
			c, err := awaitCallback(ctx, ln, "st4te")
			done <- res{c, err}
		}()
		var status int
		for _, q := range strings.Split(query, "|") {
			r, err := http.Get("http://" + ln.Addr().String() + "/callback?" + q)
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
			status = r.StatusCode
		}
		r := <-done
		return status, r.code, r.err
	}
	if st, code, err := get("code=abc&state=st4te"); err != nil || code != "abc" || st != 200 {
		t.Fatalf("good: %d %q %v", st, code, err)
	}
	// a wrong state is refused and the right one still gets through
	if st, code, err := get("code=evil&state=other|code=abc&state=st4te"); err != nil || code != "abc" || st != 200 {
		t.Fatalf("after wrong state: %d %q %v", st, code, err)
	}
	if _, code, err := get("error=access_denied&state=st4te"); err == nil || code != "" || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("denied: %q %v", code, err)
	}
}

func TestPiperStepNeedsRootfs(t *testing.T) {
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=1\n")}
	ok, detail, err := checkPiper(e)
	if err != nil || ok || detail != "нужен rootfs" {
		t.Fatalf("ok=%v detail=%q err=%v", ok, detail, err)
	}
	e.d = fakeDevice("__librestation_rc=0\n")
	if ok, detail, err := checkPiper(e); err != nil || !ok {
		t.Fatalf("installed: ok=%v detail=%q err=%v", ok, detail, err)
	}
}

func TestFetchCachedChecksAndDeletes(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		io.WriteString(w, "voice")
	}))
	defer srv.Close()
	sum := sha256.Sum256([]byte("voice"))
	dir := t.TempDir()
	d := download{"v.onnx", srv.URL + "/v.onnx", hex.EncodeToString(sum[:])}
	for range 2 { // the second call uses the cache
		p, err := fetchCached(newUI(false), dir, d)
		if err != nil || p != filepath.Join(dir, "v.onnx") {
			t.Fatalf("%q %v", p, err)
		}
	}
	if hits != 1 {
		t.Fatalf("%d downloads, want 1", hits)
	}
	bad := download{"bad.onnx", srv.URL + "/bad.onnx", strings.Repeat("0", 64)}
	if _, err := fetchCached(newUI(false), dir, bad); err == nil {
		t.Fatal("wrong hash accepted")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "bad.onnx*")); len(m) != 0 {
		t.Fatalf("mismatching download kept: %v", m)
	}
}

func TestExchangeCode(t *testing.T) {
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		form = r.PostForm
		if r.PostForm.Get("code") == "bad" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"Invalid authorization code"}`)
			return
		}
		io.WriteString(w, `{"access_token":"a","refresh_token":"r-1"}`)
	}))
	defer srv.Close()
	got, err := exchangeCode(srv.URL, "cid", "good", "ver")
	if err != nil || got != "r-1" {
		t.Fatalf("%q %v", got, err)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("client_id") != "cid" || form.Get("code_verifier") != "ver" || form.Get("redirect_uri") != spotifyRedirectURI {
		t.Fatalf("form %v", form)
	}
	if _, err := exchangeCode(srv.URL, "cid", "bad", "ver"); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("error %v", err)
	}
}

func TestCheckSpotify(t *testing.T) {
	linked := "null"
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `{"assistant":{"spotify_linked":`+linked+`}}`)
	}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	oldPort, oldPoll := panelPort, spotifyPoll
	panelPort, spotifyPoll = port, time.Millisecond
	defer func() { panelPort, spotifyPoll = oldPort, oldPoll }()
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=0\n"), host: host}

	if ok, detail, err := checkSpotify(e); err != nil || ok || !strings.Contains(detail, "проверяет") || calls != spotifyPolls {
		t.Fatalf("null: ok=%v %q %v after %d polls", ok, detail, err, calls)
	}
	linked = "false"
	calls = 0
	if ok, detail, err := checkSpotify(e); err != nil || ok || !strings.Contains(detail, "не принял") || calls != spotifyPolls {
		t.Fatalf("false: ok=%v %q %v", ok, detail, err)
	}
	linked = "true"
	if ok, _, err := checkSpotify(e); err != nil || !ok {
		t.Fatalf("true: ok=%v %v", ok, err)
	}
	e.d = fakeDevice("__librestation_rc=1\n") // no token file
	if ok, _, err := checkSpotify(e); err != nil || ok {
		t.Fatalf("no file: ok=%v %v", ok, err)
	}
}

func TestExchangeCodeErrorBodies(t *testing.T) {
	status, body := 502, strings.Repeat("x", 500)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	_, err := exchangeCode(srv.URL, "c", "c", "v")
	if err == nil || len(err.Error()) > 300 {
		t.Fatalf("long body: %v", err)
	}
	status, body = 200, `{"access_token":"SECRET"}`
	_, err = exchangeCode(srv.URL, "c", "c", "v")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("200 body: %v", err)
	}
}

func TestCheckAssistantStockSounds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"assistant":{"status":{"state":"idle"}}}`)
	}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	oldPort := panelPort
	panelPort = port
	defer func() { panelPort = oldPort }()

	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=0\n"), host: host}
	if ok, detail, err := checkAssistant(e); err != nil || !ok {
		t.Fatalf("good: ok=%v %q %v", ok, detail, err)
	}
	e.d = fakeDevice("bad=no_internet\r\n__librestation_rc=0\n")
	if ok, detail, err := checkAssistant(e); err != nil || ok || !strings.Contains(detail, "no_internet.wav") || strings.Contains(detail, "something_went_wrong") {
		t.Fatalf("bad: ok=%v %q %v", ok, detail, err)
	}
}

// modelDevice is a fake speaker: root scripts land in log and succeed, and
// `adb pull` of a model file copies it from src (a missing one fails).
func modelDevice(log, src string) *adb.Device {
	return &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		if len(args) == 5 && args[2] == "pull" {
			return exec.Command("cp", filepath.Join(src, filepath.Base(args[3])), args[4])
		}
		return exec.Command("sh", "-c", "cat >>\"$1\"; printf '__librestation_rc=0\\n'", "sh", log)
	}}
}

// stubLoad replaces the host-side model check for one test.
func stubLoad(t *testing.T, f func(dir string) error) {
	old := loadYcmd
	loadYcmd = f
	t.Cleanup(func() { loadYcmd = old })
}

func TestCheckYcmd(t *testing.T) {
	log := filepath.Join(t.TempDir(), "scripts")
	src := t.TempDir()
	for _, f := range ycmdFiles {
		os.WriteFile(filepath.Join(src, f), []byte("data of "+f), 0o644)
	}
	var loaded []string
	stubLoad(t, func(dir string) error {
		for _, f := range ycmdFiles {
			b, _ := os.ReadFile(filepath.Join(dir, f))
			loaded = append(loaded, string(b))
		}
		return nil
	})
	e := &env{u: newUI(false), d: modelDevice(log, src)}
	if ok, _, err := checkYcmd(e); err != nil || !ok {
		t.Fatalf("in place: ok=%v err=%v", ok, err)
	}
	b, _ := os.ReadFile(log)
	for i, f := range ycmdFiles {
		if !strings.Contains(string(b), "test -s "+ycmdDir+"/"+f) {
			t.Errorf("%s is not checked:\n%s", f, b)
		}
		if loaded[i] != "data of "+f {
			t.Errorf("%s pulled as %q", f, loaded[i])
		}
	}
	e.d = fakeDevice("__librestation_rc=1\n")
	if ok, _, err := checkYcmd(e); err != nil || ok {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
}

// TestCheckYcmdUnreadable: files in place that the model loader rejects.
func TestCheckYcmdUnreadable(t *testing.T) {
	src := t.TempDir()
	for _, f := range ycmdFiles {
		os.WriteFile(filepath.Join(src, f), []byte("not a model"), 0o644)
	}
	e := &env{u: newUI(false), d: modelDevice(filepath.Join(t.TempDir(), "scripts"), src)}
	ok, detail, err := checkYcmd(e)
	if err != nil || ok || !strings.HasPrefix(detail, "модель не читается: ") {
		t.Fatalf("ok=%v %q err=%v", ok, detail, err)
	}
	os.Remove(filepath.Join(src, "words.txt"))
	ok, detail, err = checkYcmd(e)
	if err != nil || ok || !strings.HasPrefix(detail, "не удалось скачать модель с колонки: ") {
		t.Fatalf("pull fails: ok=%v %q err=%v", ok, detail, err)
	}
}

// TestCheckYcmdReal loads the real model through the fake speaker.
func TestCheckYcmdReal(t *testing.T) {
	src := os.Getenv("YCMD_DIR")
	if src == "" {
		t.Skip("YCMD_DIR not set")
	}
	e := &env{u: newUI(false), d: modelDevice(filepath.Join(t.TempDir(), "scripts"), src)}
	if ok, detail, err := checkYcmd(e); err != nil || !ok {
		t.Fatalf("ok=%v %q err=%v", ok, detail, err)
	}
}

func TestFixYcmdWithoutAPK(t *testing.T) {
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=1\n")}
	err := fixYcmd(e)
	if err == nil || !strings.Contains(err.Error(), "нет ServicesIosdk.apk") {
		t.Fatalf("err = %v", err)
	}
}

func TestFixYcmdExtractsFromAPK(t *testing.T) {
	log := filepath.Join(t.TempDir(), "scripts")
	d := &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		// Everything pushed to the fake speaker lands in log; every root
		// script succeeds, so the services count as running.
		return exec.Command("sh", "-c", "cat >>\"$1\"; printf '__librestation_rc=0\\n'", "sh", log)
	}}
	e := &env{u: newUI(false), d: d}
	stubLoad(t, func(string) error { return nil })
	if err := fixYcmd(e); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "unzip -o -j") || strings.Contains(string(b), " -j ") {
		t.Errorf("busybox unzip has no -j:\n%s", b)
	}
	for _, want := range []string{
		"/vendor/xbin/busybox unzip -o " + ycmdAPK,
		"'assets/quark/spotter_models/command/*'",
		"-d " + ycmdTmp + " || true",
		"mv " + ycmdTmp + "/assets/quark/spotter_models/command/words.txt " + ycmdDir + "/",
		"rm -rf " + ycmdTmp,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in the scripts sent to the speaker:\n%s", want, b)
		}
	}
}

func TestFixYcmdEmptyExtraction(t *testing.T) {
	dir := t.TempDir()
	last := filepath.Join(dir, "last")
	// A script arrives on stdin (the push), then runs without stdin; the
	// model files count as missing: the verification script has "test -s".
	d := &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", `in=$(cat); if [ -n "$in" ]; then printf '%s' "$in" >"$1"; else case "$(cat "$1")" in *"test -s"*) echo __librestation_rc=1;; *) echo __librestation_rc=0;; esac; fi`, "sh", last)
	}}
	e := &env{u: newUI(false), d: d}
	err := fixYcmd(e)
	if err == nil || !strings.Contains(err.Error(), "нет модели быстрых команд") {
		t.Fatalf("err = %v", err)
	}
}

func stubLoadVAD(t *testing.T, f func(dir string) error) {
	old := loadVAD
	loadVAD = f
	t.Cleanup(func() { loadVAD = old })
}

func TestCheckVAD(t *testing.T) {
	log := filepath.Join(t.TempDir(), "scripts")
	src := t.TempDir()
	for _, f := range vadFiles {
		os.WriteFile(filepath.Join(src, f), []byte("vad of "+f), 0o644)
	}
	var loaded []string
	stubLoadVAD(t, func(dir string) error {
		for _, f := range vadFiles {
			b, _ := os.ReadFile(filepath.Join(dir, f))
			loaded = append(loaded, string(b))
		}
		return nil
	})
	e := &env{u: newUI(false), d: modelDevice(log, src)}
	if ok, _, err := checkVAD(e); err != nil || !ok {
		t.Fatalf("in place: ok=%v err=%v", ok, err)
	}
	b, _ := os.ReadFile(log)
	for i, f := range vadFiles {
		if !strings.Contains(string(b), "test -s "+vadDir+"/"+f) {
			t.Errorf("%s is not checked:\n%s", f, b)
		}
		if loaded[i] != "vad of "+f {
			t.Errorf("%s pulled as %q", f, loaded[i])
		}
	}
	e.d = fakeDevice("__librestation_rc=1\n")
	if ok, _, err := checkVAD(e); err != nil || ok {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
}

func TestFixVAD(t *testing.T) {
	// Missing APK.
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=1\n")}
	if err := fixVAD(e); err == nil || !strings.Contains(err.Error(), "нет ServicesIosdk.apk") {
		t.Fatalf("no apk err = %v", err)
	}

	// Empty extraction.
	dir := t.TempDir()
	last := filepath.Join(dir, "last")
	e.d = &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", `in=$(cat); if [ -n "$in" ]; then printf '%s' "$in" >"$1"; else case "$(cat "$1")" in *"test -s"*) echo __librestation_rc=1;; *) echo __librestation_rc=0;; esac; fi`, "sh", last)
	}}
	if err := fixVAD(e); err == nil || !strings.Contains(err.Error(), "нет модели детектора речи") {
		t.Fatalf("empty extraction err = %v", err)
	}

	// Extracts and moves into vadDir.
	log := filepath.Join(t.TempDir(), "scripts")
	e.d = &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "cat >>\"$1\"; printf '__librestation_rc=0\\n'", "sh", log)
	}}
	stubLoadVAD(t, func(string) error { return nil })
	if err := fixVAD(e); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{
		"/vendor/xbin/busybox unzip -o " + ycmdAPK,
		"'assets/quark/spotter_models/vad/*'",
		"-d " + ycmdTmp + " || true",
		"mv " + ycmdTmp + "/assets/quark/spotter_models/vad/words.txt " + vadDir + "/",
		"rm -rf " + ycmdTmp,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in scripts:\n%s", want, b)
		}
	}
}

func TestDownloadRootfsVerifiesHash(t *testing.T) {
	body := []byte("rootfs bytes")
	sum := sha256.Sum256(body)
	good := hex.EncodeToString(sum[:])
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write(body)
	}))
	defer srv.Close()
	u := &ui{}

	dest := filepath.Join(t.TempDir(), "rootfs.tar.xz")
	if err := downloadRootfs(u, srv.URL, dest, good); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); !bytes.Equal(b, body) {
		t.Fatalf("downloaded %q", b)
	}

	// a matching file is reused without touching the network
	if err := downloadRootfs(u, srv.URL, dest, good); err != nil || hits != 1 {
		t.Fatalf("err %v, %d requests", err, hits)
	}

	// a wrong hash fails and leaves nothing behind
	bad := filepath.Join(t.TempDir(), "rootfs.tar.xz")
	if err := downloadRootfs(u, srv.URL, bad, "00"+good[2:]); err == nil {
		t.Fatal("hash mismatch accepted")
	}
	if _, err := os.Stat(bad); err == nil {
		t.Fatal("bad download not deleted")
	}

	// a stale file with another hash is replaced
	if err := os.WriteFile(bad, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := downloadRootfs(u, srv.URL, bad, good); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bad); !bytes.Equal(b, body) {
		t.Fatalf("stale file kept: %q", b)
	}
}

func TestSoloistBinaryFromFolder(t *testing.T) {
	dir := t.TempDir()
	if _, err := soloistBinary(dir); err == nil {
		t.Fatal("empty folder accepted")
	}
	bin := filepath.Join(dir, "soloist")
	os.WriteFile(bin, []byte("ELF"), 0o755)
	if got, err := soloistBinary(dir); err != nil || got != bin {
		t.Fatalf("folder: %q, %v", got, err)
	}
	if got, err := soloistBinary(bin); err != nil || got != bin {
		t.Fatalf("file: %q, %v", got, err)
	}
}

func TestJavaEnvFile(t *testing.T) {
	got, err := javaEnvFile("/system/framework/core.jar:/system/framework/ext.jar\r\n/system\r\n/data\r\n")
	want := "export BOOTCLASSPATH=\"/system/framework/core.jar:/system/framework/ext.jar\"\n" +
		"export ANDROID_ROOT=\"/system\"\nexport ANDROID_DATA=\"/data\"\n"
	if err != nil || string(got) != want {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{
		"\n/system\n/data\n",                   // empty BOOTCLASSPATH
		"/a.jar\n\n/data\n",                    // empty ANDROID_ROOT
		"/a.jar\n/system\n",                    // a variable missing
		"warning: x\n/a.jar\n/system\n/data\n", // stray output
		"/a.jar\";reboot;\"\n/system\n/data\n", // shell metacharacters
	} {
		if _, err := javaEnvFile(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestCheckJavaEnvReportsWhy(t *testing.T) {
	e := &env{u: newUI(false), d: fakeDevice("javaenv.sh не задаёт ANDROID_ROOT\n__librestation_rc=1\n")}
	ok, detail, err := checkJavaEnv(e)
	if err != nil || ok || detail != "javaenv.sh не задаёт ANDROID_ROOT" {
		t.Fatalf("ok=%v detail=%q err=%v", ok, detail, err)
	}
	e.d = fakeDevice("__librestation_rc=0\n")
	if ok, _, err := checkJavaEnv(e); err != nil || !ok {
		t.Fatalf("valid: ok=%v err=%v", ok, err)
	}
}

func TestFixAlarmSoundsWithoutAPK(t *testing.T) {
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=1\n")}
	err := fixAlarmSounds(e)
	if err == nil || !strings.Contains(err.Error(), "нет ServicesIosdk.apk") {
		t.Fatalf("err = %v", err)
	}
}

func TestFixAlarmSoundsExtractsFromAPK(t *testing.T) {
	log := filepath.Join(t.TempDir(), "scripts")
	d := &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "cat >>\"$1\"; printf '__librestation_rc=0\\n'", "sh", log)
	}}
	e := &env{u: newUI(false), d: d}
	if err := fixAlarmSounds(e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"'assets/quark/sounds/common/alarm.mp3'",
		"mv " + ycmdTmp + "/assets/quark/sounds/common/timer.wav " + alarmSoundDir + "/",
		"test -s " + alarmSoundDir + "/kids.wav",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in the scripts:\n%s", want, b)
		}
	}
}

func TestFixBTSoundsWithoutAPK(t *testing.T) {
	e := &env{u: newUI(false), d: fakeDevice("__librestation_rc=1\n")}
	err := fixBTSounds(e)
	if err == nil || !strings.Contains(err.Error(), "нет ServicesIosdk.apk") {
		t.Fatalf("err = %v", err)
	}
}

func TestFixBTSoundsExtractsAndDecodes(t *testing.T) {
	log := filepath.Join(t.TempDir(), "scripts")
	d := &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", "cat >>\"$1\"; printf '__librestation_rc=0\\n'", "sh", log)
	}}
	e := &env{u: newUI(false), d: d}
	if err := fixBTSounds(e); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"'assets/quark/sounds/common/bluetooth_turning_on_jingle.opus'",
		"'assets/quark/sounds/common/bluetooth_turning_off_jingle.opus'",
		"'assets/quark/sounds/ru-RU/bluetooth_turning_on.mp3'",
		"'assets/quark/sounds/ru-RU/bluetooth_turning_off.mp3'",
		"mv " + ycmdTmp + "/assets/quark/sounds/ru-RU/bluetooth_turning_on.mp3 ",
		"echo \"decode " + ycmdTmp + "/assets/quark/sounds/common/bluetooth_turning_${w}_jingle.opus " + btSoundDir + "/bluetooth_turning_${w}_jingle.wav\"",
		"| sh " + voiceDir + "/btctl.sh",
		"rm -rf " + ycmdTmp,
		"test -s " + btSoundDir + "/bluetooth_turning_on_jingle.wav",
		"test -s " + btSoundDir + "/bluetooth_turning_off_jingle.wav",
		"test -s " + btSoundDir + "/bluetooth_turning_on.mp3",
		"test -s " + btSoundDir + "/bluetooth_turning_off.mp3",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in the scripts:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "mv "+ycmdTmp+"/assets/quark/sounds/common/bluetooth_turning_on_jingle.opus") {
		t.Error("the opus jingle is kept instead of decoded")
	}
}

func TestFixBTSoundsReportsMissingFiles(t *testing.T) {
	// The fix script runs, but the check after it finds no sounds: the fake
	// keeps the last script written and fails the one that only tests files.
	last := filepath.Join(t.TempDir(), "last")
	d := &adb.Device{Serial: "fake", Command: func(args ...string) *exec.Cmd {
		return exec.Command("sh", "-c", `s=$(cat); [ -n "$s" ] && printf '%s' "$s" >"$1"
case "$(cat "$1")" in *unzip*|*"test -f"*) rc=0 ;; *"test -s"*) rc=1 ;; *) rc=0 ;; esac
printf '__librestation_rc=%s\n' $rc`, "sh", last)
	}}
	e := &env{u: newUI(false), d: d}
	if err := fixBTSounds(e); err == nil || !strings.Contains(err.Error(), "звуки Bluetooth не получились") {
		t.Fatalf("err = %v", err)
	}
}

func TestAirPlayInstallAndExportClean(t *testing.T) {
	s := airplayInstallScript()
	for _, want := range []string{
		airplayArchive.name,
		"shairport-sync-dbus-policy.conf",
		"avahi-daemon libavahi-client3 libgcrypt20 libplist-2.0-4 libconfig11 libpopt0",
		"apt-get clean",
		"host-name=librestation",
		"allow-interfaces=wlan0",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in airplayInstallScript:\n%s", want, s)
		}
	}
	pack := packScript()
	for _, clean := range []string{
		rootfs + "/tmp/airplay-out.fifo",
		rootfs + "/run/dbus/system_bus_socket",
		rootfs + "/run/avahi-daemon/pid",
	} {
		if !strings.Contains(pack, clean) {
			t.Errorf("missing %q in packScript:\n%s", clean, pack)
		}
	}
}
