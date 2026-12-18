package ycmd

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const synthVADConfig = " B<Nnet3> \n" +
	"input-node name=input dim=40\n" +
	"component-node name=feat component=feat input=input\n" +
	"component-node name=times component=times input=feat\n" +
	"component-node name=relu component=relu input=times\n" +
	"component-node name=head component=head input=relu\n" +
	"component-node name=sm component=sm input=head\n" +
	"output-node name=output input=sm objective=linear\n"

func synthVADModelDir(t *testing.T, flags, words string) string {
	t.Helper()
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	comps := []synthComp{
		{"feat", "Q16FixedAffineComponent", cat(lin(synthFeatS, 2, 40, synthFeat), []byte("<BiasParams> "), fv([]float32{-1, -1}))},
		{"times", "Q16GroupConvCorouComponent", cat(lin(synthConvS, 2, 3, synthConvQ),
			[]byte("<BiasParams> "), fv(synthConvB), []byte("<ContextParam> "), i32(2))},
		{"relu", "RectifiedLinearComponent", cat([]byte("<Dim> "), i32(2),
			[]byte("<ValueAvg> FV "), i32(0), []byte("<Count> \x08\x00\x00\x00\x00\x00\x00\x00\x00"))},
		{"head", "Q16FixedAffineComponent", cat(lin(synthHeadS, 2, 2, []int16{0, 0, -6000, 6000}), []byte("<BiasParams> "), fv([]float32{0.5, -0.5}))},
		{"sm", "SoftmaxComponent", cat([]byte("<Dim> "), i32(2),
			[]byte("<ValueAvg> FV "), i32(0), []byte("<Count> \x08\x00\x00\x00\x00\x00\x00\x00\x00"))},
	}
	dir := t.TempDir()
	mustWrite := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("acoustic_model.nnet", synthNet(synthVADConfig, comps))
	mustWrite("flags.txt", []byte(flags))
	mustWrite("words.txt", []byte(words))
	return dir
}

const defaultVADFlags = "version vad-synth-v1\nthreshold 0.9\ndither 0.1\n"
const defaultVADWords = "<speech_finished> 0\n<speech_started> 1\n"

func TestLoadVADErrors(t *testing.T) {
	// Missing file.
	if _, err := LoadVAD(t.TempDir()); err == nil {
		t.Fatal("empty dir loaded")
	}
	cases := []struct {
		name, flags, words, want string
	}{
		{"no version", "threshold 0.9\n", defaultVADWords, "no version"},
		{"bad threshold low", "version v1\nthreshold 0\n", defaultVADWords, "bad threshold"},
		{"bad threshold high", "version v1\nthreshold 1.2\n", defaultVADWords, "bad threshold"},
		{"bad dither", "version v1\nthreshold 0.9\ndither -1\n", defaultVADWords, "bad dither"},
		{"no speech_started", defaultVADFlags, "sil 0\nspeech 1\n", "<speech_started>"},
		{"posterior mismatch", defaultVADFlags, "<speech_finished> 0\n<speech_started> 1\nextra 2\n", "posteriors"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := synthVADModelDir(t, tc.flags, tc.words)
			_, err := LoadVAD(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func pushVADChunks(v *VAD, pcm []float32, chunk int) []float32 {
	var out []float32
	for len(pcm) > 0 {
		n := min(chunk, len(pcm))
		v.Push(pcm[:n], func(p float32) { out = append(out, p) })
		pcm = pcm[n:]
	}
	return out
}

func TestVADPushChunking(t *testing.T) {
	dir := synthVADModelDir(t, defaultVADFlags, defaultVADWords)
	m, err := LoadVAD(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Lookahead() != 2 || m.Threshold != 0.9 || m.Version != "vad-synth-v1" {
		t.Fatalf("loaded model = %+v", m)
	}

	pcm := words()
	var base []float32
	for _, chunk := range []int{160, 320, 7, 4096} {
		v := NewVAD(m)
		got := pushVADChunks(v, pcm, chunk)
		if chunk == 160 {
			base = got
			if len(base) == 0 {
				t.Fatal("no VAD frames produced")
			}
			continue
		}
		if len(got) != len(base) {
			t.Fatalf("chunk %d: len %d, want %d", chunk, len(got), len(base))
		}
		for i := range got {
			if math.Abs(float64(got[i]-base[i])) > 1e-6 {
				t.Fatalf("chunk %d frame %d: %v != %v", chunk, i, got[i], base[i])
			}
		}
	}

	v := NewVAD(m)
	v.Push(pcm[:20000], nil)
	v.Reset()
	got := pushVADChunks(v, pcm, 320)
	if fmt.Sprint(got) != fmt.Sprint(base) {
		t.Fatalf("after Reset probabilities differ")
	}
}

func TestVADPushNoAlloc(t *testing.T) {
	dir := synthVADModelDir(t, defaultVADFlags, defaultVADWords)
	m, err := LoadVAD(dir)
	if err != nil {
		t.Fatal(err)
	}
	v := NewVAD(m)
	pcm := words()
	var count int
	v.Push(pcm[:16000], nil)
	pos := 16000
	allocs := testing.AllocsPerRun(100, func() {
		v.Push(pcm[pos:pos+320], func(float32) { count++ })
		pos = 16000 + (pos-16000+320)%(len(pcm)-16320)
	})
	if allocs != 0 {
		t.Errorf("Push allocates %v times per 20 ms", allocs)
	}
	if count == 0 {
		t.Error("no frames emitted while measuring")
	}
}

func TestRealVAD(t *testing.T) {
	dir := os.Getenv("YVAD_DIR")
	if dir == "" {
		t.Skip("YVAD_DIR not set")
	}
	m, err := LoadVAD(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != TestedVADVersion {
		t.Fatalf("version = %q, want %q", m.Version, TestedVADVersion)
	}
	if m.Threshold != 0.9 {
		t.Fatalf("threshold = %v, want 0.9", m.Threshold)
	}
	if m.Lookahead() != 11 {
		t.Fatalf("lookahead = %d, want 11", m.Lookahead())
	}

	v := NewVAD(m)
	// Silence stays well below 0.5.
	sil := make([]float32, 16000)
	var maxP float32
	v.Push(sil, func(p float32) { maxP = max(maxP, p) })
	if maxP >= 0.5 {
		t.Fatalf("silence max prob = %.3f, want < 0.5", maxP)
	}

	// White noise at -35 dBFS scaled by InputGain stays below 0.5.
	v.Reset()
	r := rand.New(rand.NewSource(1))
	amp := 32768 * math.Pow(10, -35.0/20) * InputGain
	wn := make([]float32, 16000)
	for i := range wn {
		wn[i] = float32(r.NormFloat64() * amp)
	}
	maxP = 0
	v.Push(wn, func(p float32) { maxP = max(maxP, p) })
	if maxP >= 0.5 {
		t.Fatalf("white noise -35 dBFS max prob = %.3f, want < 0.5", maxP)
	}
}
