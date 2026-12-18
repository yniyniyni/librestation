package ycmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// TestedVADVersion is the neural VAD model build this package was developed
// and verified against; LoadVAD accepts others (the format is the same) but
// callers may warn.
const TestedVADVersion = "vad-human-detector-20Oct23-50k-rt-split"

const speechStartedLabel = "<speech_started>"

// VADModel is a parsed firmware speech detector: its neural network, output
// class index, firing threshold, dither, and total conv lookahead in frames.
type VADModel struct {
	Version   string
	Threshold float64
	Dither    float64

	speechIdx int
	lookahead int
	net       []*node
}

// Lookahead returns how many 10 ms input frames the network looks ahead before
// emitting the matching output frame.
func (m *VADModel) Lookahead() int { return m.lookahead }

// LoadVAD reads acoustic_model.nnet, flags.txt and words.txt from dir.
func LoadVAD(dir string) (*VADModel, error) {
	data, err := os.ReadFile(filepath.Join(dir, "acoustic_model.nnet"))
	if err != nil {
		return nil, fmt.Errorf("ycmd: %w", err)
	}
	flags, err := loadFlags(filepath.Join(dir, "flags.txt"))
	if err != nil {
		return nil, err
	}
	words, err := loadWords(filepath.Join(dir, "words.txt"))
	if err != nil {
		return nil, err
	}
	version := flags["version"]
	if version == "" {
		return nil, errors.New("ycmd: flags.txt: no version")
	}
	thr, err := strconv.ParseFloat(flags["threshold"], 64)
	if err != nil || thr <= 0 || thr >= 1 {
		return nil, fmt.Errorf("ycmd: flags.txt: bad threshold %q", flags["threshold"])
	}
	var dither float64
	if raw := flags["dither"]; raw != "" {
		dither, err = strconv.ParseFloat(raw, 64)
		if err != nil || dither < 0 {
			return nil, fmt.Errorf("ycmd: flags.txt: bad dither %q", raw)
		}
	}
	speechIdx := slices.Index(words, speechStartedLabel)
	if speechIdx < 0 {
		return nil, fmt.Errorf("ycmd: words.txt: no %s", speechStartedLabel)
	}
	net, err := parseNnet(data)
	if err != nil {
		return nil, fmt.Errorf("ycmd: acoustic_model.nnet: %w", err)
	}
	if n := posteriors(net); n != len(words) {
		return nil, fmt.Errorf("ycmd: acoustic_model.nnet gives %d posteriors, words.txt has %d words", n, len(words))
	}
	var lookahead int
	for _, nd := range net {
		if nd.kind == kindConv {
			lookahead += nd.context
		}
	}
	return &VADModel{
		Version:   version,
		Threshold: thr,
		Dither:    dither,
		speechIdx: speechIdx,
		lookahead: lookahead,
		net:       net,
	}, nil
}

// VAD is the streaming neural voice activity detector over one VADModel.
// It is not safe for concurrent use.
type VAD struct {
	fb        fbank
	nn        *nnet
	speechIdx int
	threshold float64
	lookahead int
	feat      [numMel]float32
}

// NewVAD makes a streaming speech detector over m. Several instances may share m.
func NewVAD(m *VADModel) *VAD {
	v := &VAD{
		nn:        newNnet(m.net),
		speechIdx: m.speechIdx,
		threshold: m.Threshold,
		lookahead: m.lookahead,
	}
	v.fb.init()
	if m.Dither > 0 {
		v.fb.dither, v.fb.rng = m.Dither, 2463534242
	}
	return v
}

// Threshold returns the speech probability threshold configured by the model.
func (v *VAD) Threshold() float64 { return v.threshold }

// Lookahead returns how many 10 ms input frames the network looks ahead.
func (v *VAD) Lookahead() int { return v.lookahead }

// Reset forgets all queued audio and network history, as if the detector were new.
func (v *VAD) Reset() {
	v.fb.reset()
	if v.fb.dither > 0 {
		v.fb.rng = 2463534242
	}
	v.nn.reset()
}

// Push feeds 16 kHz samples at InputGain scale, in any chunking, and calls
// onFrame (if not nil) with the speech posterior in [0, 1] for each completed
// 10 ms frame once the network lookahead is filled. In steady state Push does
// not allocate.
func (v *VAD) Push(pcm []float32, onFrame func(prob float32)) {
	for len(pcm) > 0 {
		n, ok := v.fb.fill(pcm)
		pcm = pcm[n:]
		if !ok {
			continue
		}
		v.fb.frame(v.feat[:])
		if v.nn.add(v.feat[:]) {
			v.emit(onFrame)
		}
	}
	v.emit(onFrame)
}

func (v *VAD) emit(onFrame func(prob float32)) {
	if v.nn.nin == 0 {
		return
	}
	post := v.nn.run()
	for len(post) > 0 {
		if onFrame != nil {
			onFrame(post[v.speechIdx])
		}
		post = post[v.nn.nPost:]
	}
}
