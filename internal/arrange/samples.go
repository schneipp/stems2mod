// Package arrange turns analysed stems into a ProTracker module: it renders
// the sample set within a memory budget, quantises events to the tracker
// grid, distributes them over the four channels and builds patterns.
package arrange

import (
	"math"
	"math/rand"

	"stems2mod/internal/dsp"
	"stems2mod/internal/mod"
)

// SampleSource is one sample before conversion to 8 bit.
type SampleSource struct {
	Name  string
	Audio []float64 // original resolution, trimmed
	// Runs, if set, replaces Audio: stretches of audio packed one after
	// another into one sample, each starting on a 256-byte boundary so the
	// 9xx sample-offset command can jump to it.
	Runs [][]float64
	Rate int     // rate of Audio / Runs
	Peak float64 // peak before normalisation
	Note int     // playback note; the sample is rendered at that note's rate
}

// Seconds returns the sample's length (without packing gaps).
func (s *SampleSource) Seconds() float64 {
	n := len(s.Audio)
	for _, r := range s.Runs {
		n += len(r)
	}
	return float64(n) / float64(s.Rate)
}

// Bytes returns the 8-bit size when rendered at its note.
func (s *SampleSource) Bytes() int {
	n := int(s.Seconds()*mod.RateForNote(s.Note)) + 2
	n += 256 * max(0, len(s.Runs)-1) // worst-case alignment gaps
	n += n & 1
	return min(n, mod.MaxSampleBytes)
}

// TrimTail removes the decay below floorDB (relative to the peak) and adds
// a short fade so the cut does not click.
func TrimTail(x []float64, rate int, floorDB float64) []float64 {
	peak := dsp.Peak(x)
	if peak == 0 {
		return x[:0]
	}
	thr := peak * math.Pow(10, floorDB/20)
	end := len(x)
	for end > 0 && math.Abs(x[end-1]) < thr {
		end--
	}
	out := append([]float64(nil), x[:end]...)
	fade := min(len(out), rate/200) // 5 ms
	for i := 0; i < fade; i++ {
		out[len(out)-fade+i] *= 1 - float64(i+1)/float64(fade)
	}
	return out
}

// FitBudget lowers sample notes (and so their rate and size) until all
// samples together fit in budget bytes. The biggest sample is lowered first,
// one semitone at a time, but never below minNote.
func FitBudget(samples []*SampleSource, budget, minNote int) (total int, ok bool) {
	for {
		total = 0
		big := -1
		for i, s := range samples {
			b := s.Bytes()
			total += b
			if s.Note > minNote && (big < 0 || b > samples[big].Bytes()) {
				big = i
			}
		}
		if total <= budget {
			return total, true
		}
		if big < 0 {
			return total, false
		}
		samples[big].Note--
	}
}

// Render converts a sample to signed 8 bit at its note's playback rate:
// resample, normalise to full scale, TPDF dither, and prefix the two zero
// bytes ProTracker plays while a one-shot sample is idle.
func Render(s *SampleSource, rng *rand.Rand) []int8 {
	data, _ := RenderPacked(s, rng)
	return data
}

// RenderPacked is Render for samples with Runs. It also returns the byte
// offset at which each run starts. For a plain sample it returns no
// offsets.
func RenderPacked(s *SampleSource, rng *rand.Rand) ([]int8, []int) {
	target := mod.RateForNote(s.Note)
	var y []float64
	var starts []int
	if s.Runs == nil {
		y = dsp.Resample(s.Audio, float64(s.Rate), target)
	} else {
		for _, r := range s.Runs {
			// Byte position = index in y + 2 (the idle prefix below).
			pos := len(y) + 2
			if len(starts) > 0 {
				aligned := (pos + 255) &^ 255
				y = append(y, make([]float64, aligned-pos)...)
				pos = aligned
			}
			starts = append(starts, pos)
			y = append(y, dsp.Resample(r, float64(s.Rate), target)...)
		}
	}
	peak := dsp.Peak(y)
	gain := 0.0
	if peak > 0 {
		gain = 127 / peak
	}
	n := min(len(y)+2, mod.MaxSampleBytes)
	n &^= 1
	out := make([]int8, n)
	for i := 2; i < n; i++ {
		v := y[i-2]*gain + rng.Float64() - rng.Float64()
		v = math.Round(v)
		out[i] = int8(math.Max(-128, math.Min(127, v)))
	}
	return out, starts
}
