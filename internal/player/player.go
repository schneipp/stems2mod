// Package player renders a ProTracker module to audio, so results can be
// heard without an external player.
//
// It implements the subset of ProTracker that stems2mod writes (notes,
// sample offset 9xx, volume Cxx, speed/tempo Fxx, note delay EDx, note cut
// ECx, pattern break D00) and ignores other effects. Channels are panned like on the Amiga
// (1 and 4 left, 2 and 3 right), mixed with partial stereo separation.
package player

import (
	"math"

	"stems2mod/internal/mod"
)

// Options controls rendering.
type Options struct {
	Rate int // output rate, e.g. 44100
	// Separation is the stereo width, 0 (mono) .. 1 (hard Amiga panning).
	Separation float64
}

// Stereo is interleaved left/right audio.
type Stereo struct {
	Rate int
	L, R []float64
}

type voice struct {
	sample  *mod.Sample
	pos     float64
	step    float64
	volume  int
	playing bool
	// pending note-delay trigger
	delayTick int
	delayCell mod.Cell
	cutTick   int
}

// Render plays the whole order list once.
func Render(m *mod.Module, opt Options) Stereo {
	if opt.Rate == 0 {
		opt.Rate = 44100
	}
	speed, tempo := 6, 125
	var voices [mod.Channels]voice
	out := Stereo{Rate: opt.Rate}
	pan := [mod.Channels]float64{-1, 1, 1, -1}

	trigger := func(v *voice, c mod.Cell) {
		if c.Sample > 0 && c.Sample <= len(m.Samples) {
			v.sample = &m.Samples[c.Sample-1]
			v.volume = v.sample.Volume
		}
		if c.Note >= 0 && v.sample != nil {
			v.step = mod.PALClock / float64(mod.Periods[c.Note]) / float64(opt.Rate)
			v.pos = 0
			if c.Effect == 0x9 {
				v.pos = float64(int(c.Param) << 8)
			}
			v.playing = v.pos < float64(len(v.sample.Data))
		}
		if c.Effect == 0xC {
			v.volume = min(64, int(c.Param))
		}
	}

	frac := 0.0
	for _, pi := range m.Order {
		p := m.Patterns[pi]
		for row := 0; row < mod.Rows; row++ {
			brk := false
			for ch := range voices {
				v := &voices[ch]
				c := p[row][ch]
				v.delayTick, v.cutTick = -1, -1
				if c.Effect == 0xD {
					brk = true // pattern break; stems2mod only uses D00
				}
				if c.Effect == 0xF && c.Param > 0 {
					if c.Param < 32 {
						speed = int(c.Param)
					} else {
						tempo = int(c.Param)
					}
				}
				if c.Effect == 0xE && c.Param>>4 == 0xD && c.Param&0xF > 0 {
					v.delayTick, v.delayCell = int(c.Param&0xF), c
					continue
				}
				if c.Effect == 0xE && c.Param>>4 == 0xC {
					v.cutTick = int(c.Param & 0xF)
				}
				trigger(v, c)
			}
			for tick := 0; tick < speed; tick++ {
				for ch := range voices {
					v := &voices[ch]
					if tick == v.delayTick && tick > 0 {
						c := v.delayCell
						c.Effect, c.Param = 0, 0
						trigger(v, c)
					}
					if tick == v.cutTick {
						v.volume = 0
					}
				}
				// Samples per tick: rate * 2.5 / tempo, carrying the
				// fraction so the timing does not drift.
				exact := float64(opt.Rate)*2.5/float64(tempo) + frac
				n := int(exact)
				frac = exact - float64(n)
				mixTick(&out, voices[:], pan, opt.Separation, n)
			}
			if brk {
				break
			}
		}
	}
	return out
}

func mixTick(out *Stereo, voices []voice, pan [mod.Channels]float64, sep float64, n int) {
	base := len(out.L)
	out.L = append(out.L, make([]float64, n)...)
	out.R = append(out.R, make([]float64, n)...)
	for ch := range voices {
		v := &voices[ch]
		if !v.playing || v.sample == nil || v.volume == 0 {
			continue
		}
		data := v.sample.Data
		loopStart := float64(v.sample.LoopStart)
		loopEnd := loopStart + float64(v.sample.LoopLength)
		looped := v.sample.LoopLength > 2
		gl := 0.5 * (1 - sep*pan[ch]) // pan -1 = left
		gr := 0.5 * (1 + sep*pan[ch])
		g := float64(v.volume) / 64 / 128 / 2 // two channels per side
		for i := 0; i < n; i++ {
			if looped && v.pos >= loopEnd {
				v.pos = loopStart + math.Mod(v.pos-loopStart, float64(v.sample.LoopLength))
			}
			k := int(v.pos)
			if k >= len(data) {
				v.playing = false
				break
			}
			s0 := float64(data[k])
			s1 := s0
			if k+1 < len(data) {
				s1 = float64(data[k+1])
			}
			s := (s0 + (s1-s0)*(v.pos-float64(k))) * g
			out.L[base+i] += s * gl * 2
			out.R[base+i] += s * gr * 2
			v.pos += v.step
		}
	}
}

// Mono mixes the stereo render down.
func (s Stereo) Mono() []float64 {
	m := make([]float64, len(s.L))
	for i := range m {
		m[i] = (s.L[i] + s.R[i]) / 2
	}
	return m
}
