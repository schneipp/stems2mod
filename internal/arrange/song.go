package arrange

import (
	"fmt"
	"math"
	"sort"

	"stems2mod/internal/mod"
)

// Event is one note to be placed in the module.
type Event struct {
	Stem   int     // index of the stem; lower = more important
	Sample int     // index into the sample list (0-based)
	Time   float64 // seconds from song start
	Amp    float64 // wanted peak amplitude in the stem's scale
	// Offset starts the sample this many bytes in, with the 9xx command.
	// It must be a multiple of 256 and at most 0xFF00. Such notes play at
	// the sample's default volume, since the effect slot is taken.
	Offset int
	// Duration is how long the note keeps its channel, in seconds; 0 means
	// the rest of the sample.
	Duration float64
	// Cut silences the stem's channel (C00) instead of playing a note.
	Cut bool
}

// Timing describes how song time maps to tracker rows.
type Timing struct {
	BPM         float64
	RowsPerBeat int
	Speed       int // ticks per row
	Tempo       int // ProTracker BPM value (CIA timing)
}

// RowSeconds is the nominal length of one row in the source song.
func (t Timing) RowSeconds() float64 { return 60 / (t.BPM * float64(t.RowsPerBeat)) }

// PlaybackRowSeconds is the length of one row as the Amiga plays it.
func (t Timing) PlaybackRowSeconds() float64 { return 2.5 * float64(t.Speed) / float64(t.Tempo) }

// NewTiming picks speed and tempo for a song BPM. ProTracker plays a row
// every speed*2.5/tempo seconds, so tempo = speed*BPM*rowsPerBeat/24.
// Speed 6 is preferred because it is the convention and leaves six ticks
// for note delays.
func NewTiming(bpm float64, rowsPerBeat int) (Timing, error) {
	for _, speed := range []int{6, 5, 4, 3, 7, 8, 9, 10, 12, 2, 1} {
		tempo := int(math.Round(float64(speed) * bpm * float64(rowsPerBeat) / 24))
		if tempo >= 32 && tempo <= 255 {
			return Timing{BPM: bpm, RowsPerBeat: rowsPerBeat, Speed: speed, Tempo: tempo}, nil
		}
	}
	return Timing{}, fmt.Errorf("no ProTracker speed/tempo fits %.2f BPM at %d rows per beat", bpm, rowsPerBeat)
}

// Options controls arrangement.
type Options struct {
	Timing     Timing
	VolumeStep int // quantise volumes to this step to help pattern reuse
	// VelocityTolerance (dB) groups the levels of one sample into a few
	// velocity layers, so humanised velocities do not make every bar unique.
	VelocityTolerance float64
	NoteDelay         bool // use EDx to keep off-grid timing where the effect slot is free
	Title             string
}

// Report summarises what was built.
type Report struct {
	Events, Dropped, Delayed, Cuts int
	DroppedByStem                  map[int]int
	Rows, Positions                int
	UniquePatterns                 int
	SampleBytes                    int
}

type placed struct {
	row, tick  int
	offset     int
	cut        bool
	sample     int
	stem       int
	volume     int
	lengthRows int
}

type channelState struct {
	busyUntil int // first row at which the channel is free
	stem      int
	lastRow   int
}

// Build places events and assembles the module. samples must already be
// rendered (data) and carry their notes (sources).
func Build(sources []*SampleSource, data [][]int8, events []Event, opt Options) (*mod.Module, Report, error) {
	t := opt.Timing
	rowSec := t.RowSeconds()
	rep := Report{DroppedByStem: map[int]int{}}

	// Volume: every sample is normalised to full scale, so the volume that
	// recreates the event's level is amp / sourcePeak relative to the
	// loudest event in the song.
	loudest := 0.0
	var notesOnly []Event
	for _, e := range events {
		if !e.Cut {
			loudest = math.Max(loudest, e.Amp)
			notesOnly = append(notesOnly, e)
		}
	}
	levels := velocityLevels(notesOnly, len(sources), loudest, opt.VelocityTolerance)
	vol := func(e Event) int {
		if loudest == 0 {
			return 64
		}
		v := 64 * levels[e.Sample](e.Amp) / loudest
		if opt.VolumeStep > 1 {
			v = math.Round(v/float64(opt.VolumeStep)) * float64(opt.VolumeStep)
		}
		return int(math.Max(1, math.Min(64, math.Round(v))))
	}

	// Default sample volume = its most common event volume, so most notes
	// need no Cxx command.
	counts := make([]map[int]int, len(sources))
	for i := range counts {
		counts[i] = map[int]int{}
	}
	for _, e := range notesOnly {
		counts[e.Sample][vol(e)]++
	}
	defVol := make([]int, len(sources))
	for i, c := range counts {
		best, bn := 64, -1
		for v, n := range c {
			if n > bn || (n == bn && v > best) {
				best, bn = v, n
			}
		}
		defVol[i] = best
	}

	var notes []placed
	for _, e := range events {
		pos := math.Max(0, e.Time/rowSec)
		if e.Cut {
			notes = append(notes, placed{row: int(math.Round(pos)), stem: e.Stem, sample: e.Sample, cut: true})
			continue
		}
		p := placed{sample: e.Sample, stem: e.Stem, volume: vol(e), offset: e.Offset}
		if p.offset > 0 {
			p.volume = defVol[e.Sample]
		}
		if opt.NoteDelay && p.volume == defVol[e.Sample] && p.offset == 0 {
			p.row = int(math.Floor(pos + 0.5/float64(t.Speed)))
			p.tick = int(math.Round((pos - float64(p.row)) * float64(t.Speed)))
			if p.tick >= t.Speed {
				p.row, p.tick = p.row+1, 0
			}
			if p.tick < 0 {
				p.tick = 0
			}
		} else {
			p.row = int(math.Round(pos))
		}
		dur := e.Duration
		if dur <= 0 {
			dur = float64(len(data[e.Sample])-e.Offset) / mod.RateForNote(sources[e.Sample].Note)
		}
		p.lengthRows = int(math.Ceil(dur / rowSec))
		notes = append(notes, p)
	}
	sort.SliceStable(notes, func(a, b int) bool {
		if notes[a].row != notes[b].row {
			return notes[a].row < notes[b].row
		}
		if notes[a].cut != notes[b].cut {
			return notes[a].cut // cuts first, so a new note on that row wins
		}
		return notes[a].stem < notes[b].stem
	})
	for _, n := range notes {
		if !n.cut {
			rep.Events++
		}
	}

	// The song ends when the last sound has rung out, but at most one bar
	// after the last note.
	lastRow, endRow := 0, 0
	for _, n := range notes {
		lastRow = max(lastRow, n.row+1)
		if !n.cut {
			endRow = max(endRow, n.row+n.lengthRows)
		}
	}
	endRow = max(lastRow, min(endRow, lastRow+4*t.RowsPerBeat))
	numPat := (endRow + mod.Rows - 1) / mod.Rows
	if numPat == 0 {
		numPat = 1
	}
	if numPat > mod.MaxOrders {
		return nil, rep, fmt.Errorf("song needs %d patterns of 64 rows, ProTracker allows %d positions", numPat, mod.MaxOrders)
	}
	grid := make([]*mod.Pattern, numPat)
	for i := range grid {
		grid[i] = mod.NewPattern()
	}

	// Channel allocation: one row at a time, most important stem first.
	chans := make([]channelState, mod.Channels)
	for i := range chans {
		chans[i] = channelState{stem: -1, lastRow: -1}
	}
	for i := 0; i < len(notes); {
		row := notes[i].row
		j := i
		for j < len(notes) && notes[j].row == row {
			j++
		}
		used := [mod.Channels]bool{}
		for _, n := range notes[i:j] {
			if n.cut {
				for c, ch := range chans {
					if ch.stem == n.stem && ch.busyUntil > row && !used[c] {
						grid[row/mod.Rows][row%mod.Rows][c] = mod.Cell{Note: -1, Effect: 0xC}
						chans[c].busyUntil = row
						rep.Cuts++
					}
				}
				continue
			}
			c := pickChannel(chans, used, n, row)
			if c < 0 {
				rep.Dropped++
				rep.DroppedByStem[n.stem]++
				continue
			}
			used[c] = true
			chans[c] = channelState{busyUntil: row + n.lengthRows, stem: n.stem, lastRow: row}
			cell := mod.Cell{Note: sources[n.sample].Note, Sample: n.sample + 1}
			if n.offset > 0 {
				cell.Effect, cell.Param = 0x9, byte(n.offset>>8)
			} else if n.volume != defVol[n.sample] {
				cell.Effect, cell.Param = 0xC, byte(n.volume)
			} else if n.tick > 0 {
				cell.Effect, cell.Param = 0xE, 0xD0|byte(n.tick)
				rep.Delayed++
			}
			grid[row/mod.Rows][row%mod.Rows][c] = cell
		}
		i = j
	}

	setTempo(grid[0], t)
	if r := endRow % mod.Rows; r != 0 {
		// End the last pattern early with a pattern break (D00).
		row := &grid[numPat-1][r-1]
		for c := range row {
			if row[c].Effect == 0 && row[c].Param == 0 {
				row[c].Effect = 0xD
				break
			}
		}
	}

	// Reuse identical patterns.
	m := &mod.Module{Title: opt.Title}
	index := map[mod.Pattern]int{}
	for _, p := range grid {
		id, ok := index[*p]
		if !ok {
			id = len(m.Patterns)
			index[*p] = id
			m.Patterns = append(m.Patterns, p)
		}
		m.Order = append(m.Order, id)
	}
	if len(m.Patterns) > mod.MaxPatternsMK {
		return nil, rep, fmt.Errorf("%d unique patterns, more than the %d an M.K. module can hold", len(m.Patterns), mod.MaxPatternsMK)
	}
	for i, s := range sources {
		m.Samples = append(m.Samples, mod.Sample{Name: s.Name, Data: data[i], Volume: defVol[i]})
	}
	rep.Rows = endRow
	rep.Positions = len(m.Order)
	rep.UniquePatterns = len(m.Patterns)
	rep.SampleBytes = m.SampleBytes()
	return m, rep, nil
}

// pickChannel chooses a channel for a note: the stem's own channel if it
// is free or was last used by the same stem, then any idle channel, then
// the channel whose sound is least important and closest to finishing.
func pickChannel(chans []channelState, used [mod.Channels]bool, n placed, row int) int {
	for c, ch := range chans {
		if !used[c] && ch.stem == n.stem {
			return c
		}
	}
	for c, ch := range chans {
		if !used[c] && ch.busyUntil <= row {
			return c
		}
	}
	best, bestScore := -1, math.Inf(-1)
	for c, ch := range chans {
		if used[c] {
			continue
		}
		// Prefer stealing from less important stems, then sounds with
		// little time left.
		score := float64(ch.stem)*1000 - float64(ch.busyUntil-row)
		if score > bestScore {
			best, bestScore = c, score
		}
	}
	return best
}

// setTempo writes F0x (speed) and Fxx (tempo) into the first row, using
// empty cells first, then cells without an effect, overwriting the last
// channels if needed.
func setTempo(p *mod.Pattern, t Timing) {
	want := []byte{byte(t.Speed), byte(t.Tempo)}
	row := &p[0]
	for _, w := range want {
		slot := -1
		for c := range row { // an empty cell first, then any cell without effect
			if row[c].Effect == 0 && row[c].Param == 0 && row[c].Note < 0 {
				slot = c
				break
			}
		}
		for c := range row {
			if slot < 0 && row[c].Effect == 0 && row[c].Param == 0 {
				slot = c
			}
		}
		if slot < 0 {
			for c := len(row) - 1; c >= 0; c-- {
				if row[c].Effect != 0xF {
					slot = c
					break
				}
			}
		}
		row[slot].Effect, row[slot].Param = 0xF, w
	}
}

// velocityLevels returns, per sample, a function that maps an event level
// to the mean level of its velocity layer. Layers are built by sorting the
// sample's levels and starting a new layer whenever a level is more than
// tolDB above the quietest level of the current layer.
func velocityLevels(events []Event, nSamples int, loudest, tolDB float64) []func(float64) float64 {
	per := make([][]float64, nSamples)
	for _, e := range events {
		per[e.Sample] = append(per[e.Sample], e.Amp)
	}
	out := make([]func(float64) float64, nSamples)
	for i, amps := range per {
		if tolDB <= 0 || len(amps) == 0 {
			out[i] = func(a float64) float64 { return a }
			continue
		}
		sort.Float64s(amps)
		ratio := math.Pow(10, tolDB/20)
		type layer struct{ lo, hi, mean float64 }
		var layers []layer
		start := 0
		for k := 1; k <= len(amps); k++ {
			if k == len(amps) || amps[k] > amps[start]*ratio {
				var sum float64
				for _, a := range amps[start:k] {
					sum += a
				}
				layers = append(layers, layer{amps[start], amps[k-1], sum / float64(k-start)})
				start = k
			}
		}
		out[i] = func(a float64) float64 {
			for _, l := range layers {
				if a <= l.hi {
					return l.mean
				}
			}
			return layers[len(layers)-1].mean
		}
	}
	return out
}
