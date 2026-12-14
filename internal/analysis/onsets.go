// Package analysis finds hits in a stem and groups similar hits so that each
// group can be played back from a single sample.
package analysis

import (
	"math"
	"sort"

	"stems2mod/internal/dsp"
)

// OnsetOptions tunes onset detection.
type OnsetOptions struct {
	// Sensitivity scales the adaptive threshold; lower finds more onsets.
	Sensitivity float64
	// MinGap is the shortest distance between two onsets in seconds.
	MinGap float64
	// SilenceDB ignores onsets whose frame is quieter than this level
	// relative to the stem's peak.
	SilenceDB float64
}

// DefaultOnsetOptions works well for drum stems.
var DefaultOnsetOptions = OnsetOptions{Sensitivity: 1.5, MinGap: 0.03, SilenceDB: -50}

const (
	stftSize = 1024
	stftHop  = 128
)

// Onsets returns onset positions in samples, sorted.
//
// It uses log-magnitude spectral flux with an adaptive median threshold and
// then refines every onset to the start of the attack in the waveform.
func Onsets(x []float64, rate int, opt OnsetOptions) []int {
	// Pad the start so a hit at sample 0 still produces a rising frame.
	padded := make([]float64, stftSize+len(x))
	copy(padded[stftSize:], x)
	s := dsp.ComputeSTFT(padded, rate, stftSize, stftHop)
	nf := len(s.Mag)
	if nf < 3 {
		return nil
	}
	flux := make([]float64, nf)
	energy := make([]float64, nf)
	prev := make([]float64, len(s.Mag[0]))
	for f, mag := range s.Mag {
		var sum, e float64
		for b, m := range mag {
			lm := math.Log1p(1000 * m)
			if d := lm - prev[b]; d > 0 {
				sum += d
			}
			prev[b] = lm
			e += m * m
		}
		flux[f] = sum
		energy[f] = e
	}
	maxE := 0.0
	for _, e := range energy {
		maxE = math.Max(maxE, e)
	}
	silence := maxE * math.Pow(10, opt.SilenceDB/10)

	// Adaptive threshold: local median plus a fraction of the local mean.
	const radius = 24
	thr := make([]float64, nf)
	win := make([]float64, 0, 2*radius+1)
	for f := range flux {
		win = win[:0]
		var mean float64
		for k := max(0, f-radius); k <= min(nf-1, f+radius); k++ {
			win = append(win, flux[k])
			mean += flux[k]
		}
		mean /= float64(len(win))
		sort.Float64s(win)
		thr[f] = win[len(win)/2] + opt.Sensitivity*mean*0.5
	}
	globalMax := 0.0
	for _, v := range flux {
		globalMax = math.Max(globalMax, v)
	}

	minGap := int(opt.MinGap * float64(rate))
	var onsets []int
	last := -minGap
	for f := 1; f < nf-1; f++ {
		v := flux[f]
		if v <= thr[f] || v < flux[f-1] || v < flux[f+1] || v < 0.05*globalMax {
			continue
		}
		// Look a few frames ahead so quiet frames right before a hit pass.
		loud := false
		for k := f; k < min(nf, f+4); k++ {
			if energy[k] > silence {
				loud = true
			}
		}
		if !loud {
			continue
		}
		pos := refine(x, f*stftHop-stftSize/2, rate)
		if pos-last < minGap || !rising(energy, f) {
			continue
		}
		onsets = append(onsets, pos)
		last = pos
	}
	return onsets
}

// refine moves a frame-accurate onset to the start of the attack: it finds
// the waveform peak near the frame and walks back along a 1 ms envelope
// while the envelope is above 10 % of the peak, stopping where it starts to
// grow again (the tail of an earlier sound). It returns the quietest point
// on that walk, minus 1 ms of pre-roll.
func refine(x []float64, centre, rate int) int {
	centre = max(0, centre)
	lo := max(0, centre-stftSize)
	hi := min(len(x), centre+rate/50)
	peak, pi := 0.0, lo
	for i := lo; i < hi; i++ {
		if a := math.Abs(x[i]); a > peak {
			peak, pi = a, i
		}
	}
	if peak == 0 {
		return centre
	}
	blk := max(1, rate/1000)
	env := func(end int) float64 { // max |x| in the block ending at end
		m := 0.0
		for i := max(0, end-blk); i < end; i++ {
			m = math.Max(m, math.Abs(x[i]))
		}
		return m
	}
	limit := max(0, pi-2*stftSize)
	best, bestEnv := pi, peak
	var hist []float64 // envelope of the blocks walked so far
	for pos := pi; pos > limit; pos -= blk {
		e := env(pos)
		hist = append(hist, e)
		if e < bestEnv {
			best, bestEnv = pos, e
		}
		if bestEnv < peak*0.1 || e > 1.5*bestEnv+peak*0.02 {
			break
		}
		// Below half the peak and no longer falling steeply: we have
		// reached the floor of an earlier sound's tail.
		if n := len(hist); n > 3 && e < 0.5*peak && e > 0.75*hist[n-4] {
			break
		}
	}
	return max(0, best-blk-rate/1000)
}

// rising reports whether the energy in the frames starting at f clearly
// exceeds the energy of the frame that ends where frame f begins. Spectral
// flux also peaks inside a decaying sound (pitch sweeps, beating against an
// earlier tail); those are not new hits.
func rising(energy []float64, f int) bool {
	const span = stftSize / stftHop
	after := 0.0
	for k := f; k < min(len(energy), f+span); k++ {
		after = math.Max(after, energy[k])
	}
	before := 0.0
	if f-span >= 0 {
		before = energy[f-span]
	}
	return after > 1.25*before
}
