// Package synth renders synthetic drum stems with known hit positions, for
// tests and demos.
package synth

import (
	"math"
	"math/rand"
)

// Rate is the sample rate of all generated audio.
const Rate = 44100

// Stem is one generated track and the times (seconds) of its hits.
type Stem struct {
	Name    string
	Samples []float64
	Hits    []float64
}

// Drums renders kick, snare and hats stems plus a "drums" mix: a 16th-note
// groove with velocity variation, a fill every fourth bar, open hats that
// closed hats choke, and timing humanised by up to humanize seconds.
func Drums(bpm float64, bars int, humanize float64, seed int64) []Stem {
	rng := rand.New(rand.NewSource(seed))
	step := 60 / bpm / 4
	n := int(float64(bars*16)*step*Rate) + Rate
	kick := Stem{Name: "kick", Samples: make([]float64, n)}
	snare := Stem{Name: "snare", Samples: make([]float64, n)}
	hats := Stem{Name: "hats", Samples: make([]float64, n)}

	kickSnd, snareSnd := synthKick(), synthSnare(rng)
	closed, open := synthHat(rng, 0.04), synthHat(rng, 0.25)
	add := func(s *Stem, snd []float64, t, gain float64) {
		mixIn(s.Samples, snd, t, gain)
		s.Hits = append(s.Hits, t)
	}
	for s := 0; s < bars*16; s++ {
		bar, pos := s/16, s%16
		t := math.Max(0, float64(s)*step+(rng.Float64()*2-1)*humanize)
		vel := func(base float64) float64 { return base * (0.85 + 0.15*rng.Float64()) }
		fill := bar%4 == 3
		if pos == 0 || pos == 8 || (pos == 10 && bar%2 == 1) || (fill && pos == 14) {
			add(&kick, kickSnd, t, vel(0.9))
		}
		if pos == 4 || pos == 12 || (fill && (pos == 13 || pos == 15)) {
			g := 0.8
			if pos%4 != 0 {
				g = 0.5
			}
			add(&snare, snareSnd, t, vel(g))
		}
		choke(hats.Samples, t)
		switch {
		case pos == 14 && !fill:
			add(&hats, open, t, vel(0.5))
		case pos%2 == 0:
			add(&hats, closed, t, vel(0.6))
		default:
			add(&hats, closed, t, vel(0.3))
		}
	}
	mix := Stem{Name: "drums", Samples: make([]float64, n)}
	for i := range mix.Samples {
		mix.Samples[i] = (kick.Samples[i] + snare.Samples[i] + hats.Samples[i]) * 0.6
	}
	return []Stem{kick, snare, hats, mix}
}

func mixIn(dst, snd []float64, t, gain float64) {
	off := int(t * Rate)
	fade := Rate / 100
	for i, v := range snd {
		if left := len(snd) - i; left < fade {
			v *= float64(left) / float64(fade)
		}
		if off+i < len(dst) {
			dst[off+i] += v * gain
		}
	}
}

// choke silences whatever is still ringing in dst from time t on, the way
// a closed hi-hat cuts an open one.
func choke(dst []float64, t float64) {
	off := int(t * Rate)
	fade := Rate / 200
	for i := off; i < len(dst); i++ {
		if k := i - off; k < fade {
			dst[i] *= 1 - float64(k)/float64(fade)
		} else {
			dst[i] = 0
		}
	}
}

func synthKick() []float64 {
	n := int(0.45 * Rate)
	out := make([]float64, n)
	phase := 0.0
	for i := range out {
		t := float64(i) / Rate
		f := 45 + 110*math.Exp(-t*30)
		phase += 2 * math.Pi * f / Rate
		out[i] = math.Sin(phase) * math.Exp(-t*7)
	}
	return out
}

func synthSnare(rng *rand.Rand) []float64 {
	n := int(0.3 * Rate)
	out := make([]float64, n)
	lp := 0.0
	for i := range out {
		t := float64(i) / Rate
		noise := rng.Float64()*2 - 1
		lp += 0.5 * (noise - lp)
		tone := math.Sin(2*math.Pi*190*t) * math.Exp(-t*25)
		out[i] = 0.5*tone + 0.6*lp*math.Exp(-t*14)
	}
	return out
}

func synthHat(rng *rand.Rand, decay float64) []float64 {
	n := int((decay*4 + 0.01) * Rate)
	out := make([]float64, n)
	prev := 0.0
	for i := range out {
		t := float64(i) / Rate
		noise := rng.Float64()*2 - 1
		hp := noise - prev // crude high-pass
		prev = noise
		out[i] = 0.5 * hp * math.Exp(-t/decay)
	}
	return out
}

// Bass renders a one-bar bass line that repeats, with a different last
// bar in every four (a fill), as plain sawtooth notes.
func Bass(bpm float64, bars int) Stem {
	step := 60 / bpm / 4
	n := int(float64(bars*16)*step*Rate) + Rate
	s := Stem{Name: "bass", Samples: make([]float64, n)}
	line := []int{0, -1, 0, 12, -1, 0, 7, -1, 0, -1, 0, 12, 10, -1, 7, 5} // semitones, -1 = rest
	fill := []int{0, 3, 5, 7, 10, 12, 10, 7, 5, 3, 0, -1, 12, -1, 12, -1}
	for st := 0; st < bars*16; st++ {
		pat := line
		if st/16%4 == 3 {
			pat = fill
		}
		semi := pat[st%16]
		if semi < 0 {
			continue
		}
		f := 55 * math.Pow(2, float64(semi)/12)
		t0 := float64(st) * step
		a := int(t0 * Rate)
		l := int(step * 0.9 * Rate)
		phase := 0.0
		for i := 0; i < l && a+i < n; i++ {
			phase += f / Rate
			saw := 2*(phase-math.Floor(phase)) - 1
			env := math.Min(1, float64(i)/(0.003*Rate)) * math.Min(1, float64(l-i)/(0.005*Rate))
			s.Samples[a+i] += 0.5 * saw * env
		}
		s.Hits = append(s.Hits, t0)
	}
	return s
}
