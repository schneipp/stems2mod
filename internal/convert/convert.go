// Package convert is the whole stems-to-module pipeline behind the command
// line and the GUI: analyse each stem, share the 31 sample slots and the
// memory budget, place the events and build the module.
package convert

import (
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"regexp"
	"strings"

	"stems2mod/internal/analysis"
	"stems2mod/internal/arrange"
	"stems2mod/internal/dsp"
	"stems2mod/internal/mod"
	"stems2mod/internal/wav"
)

// Mode says how a stem is turned into samples.
type Mode int

const (
	// Hits treats the stem as one-shots (drums): every hit is a note, and
	// similar hits share a sample.
	Hits Mode = iota
	// Chunks cuts the stem into beat-long slices and stores every slice
	// that does not repeat earlier audio once; repeats replay the stored
	// slice. It works for any material (bass, vocals, pads) but needs far
	// more memory than Hits.
	Chunks
)

func (m Mode) String() string {
	if m == Chunks {
		return "chunks"
	}
	return "hits"
}

// ParseMode accepts "hits"/"drums" and "chunks"/"loops".
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(s) {
	case "hits", "drums", "oneshots":
		return Hits, nil
	case "chunks", "loops", "loop":
		return Chunks, nil
	}
	return 0, fmt.Errorf("unknown mode %q (use hits or chunks)", s)
}

var drumName = regexp.MustCompile(`(?i)kick|snare|hat|drum|perc|clap|tom|cymbal|ride|crash|shaker|rim|bd|sd|hh`)

// GuessMode picks Hits for stems whose name sounds like percussion.
func GuessMode(name string) Mode {
	if drumName.MatchString(filepath.Base(name)) {
		return Hits
	}
	return Chunks
}

// Input is one stem.
type Input struct {
	Name  string
	Audio *wav.Audio
	Mode  Mode
}

// Config holds every setting of a conversion.
type Config struct {
	BPM         float64 // 0 = estimate from the stems
	Phase       float64 // time of the first beat in seconds when BPM is given
	RowsPerBeat int
	Budget      int // sample memory in bytes
	Note        int // playback note of all samples before budget fitting
	MinNote     int
	Title       string

	Similarity        float64 // dB, hits sharing a sample
	Sensitivity       float64 // onset detection
	VelocityTolerance float64 // dB per velocity layer
	VolumeStep        int
	NoteDelay         bool

	ChunkBeats float64 // length of a chunk in beats
	Chunk      analysis.ChunkOptions
}

// DefaultConfig returns the settings the command line uses by default.
func DefaultConfig() Config {
	return Config{
		RowsPerBeat:       4,
		Budget:            1 << 20, // 1 MB of the A1200's 2 MB chip RAM
		Note:              24,      // C-3
		MinNote:           12,      // C-2
		Similarity:        6,
		Sensitivity:       analysis.DefaultOnsetOptions.Sensitivity,
		VelocityTolerance: 2.5,
		VolumeStep:        1,
		NoteDelay:         true,
		ChunkBeats:        1,
		Chunk:             analysis.DefaultChunkOptions,
	}
}

// StemSummary describes what became of one stem.
type StemSummary struct {
	Name    string
	Mode    Mode
	Events  int // hits, or chunks that sound
	Samples int // sample slots used
	Unique  int // chunks stored (Chunks mode)
	Dropped int
}

// SampleSummary describes one sample slot.
type SampleSummary struct {
	Name   string
	Note   int
	Rate   float64
	Bytes  int
	Volume int
}

// Result is a finished conversion.
type Result struct {
	Module       *mod.Module
	Report       arrange.Report
	Timing       arrange.Timing
	Estimated    bool // BPM came from EstimateTempo
	Phase        float64
	Confidence   float64
	Stems        []StemSummary
	Samples      []SampleSummary
	BudgetOK     bool
	BudgetNeeded int
	Warnings     []string
}

type stemWork struct {
	in       Input
	hits     []analysis.Hit
	clusters []analysis.Cluster
	chunks   []analysis.Chunk
	runs     []analysis.Run
	// chunk index -> (slot within this stem, run, position in run)
	loc   map[int]chunkLoc
	slots []*arrange.SampleSource
	// runs per slot, to map run starts after rendering
	slotRuns [][]int
	first    int // index of the stem's first sample in the module
}

type chunkLoc struct{ slot, run, pos int }

// Convert runs the pipeline. log receives progress messages and may be nil.
func Convert(inputs []Input, cfg Config, log func(string)) (*Result, error) {
	if log == nil {
		log = func(string) {}
	}
	if len(inputs) == 0 {
		return nil, fmt.Errorf("no stems")
	}
	res := &Result{}
	work := make([]*stemWork, len(inputs))
	onsetOpt := analysis.DefaultOnsetOptions
	onsetOpt.Sensitivity = cfg.Sensitivity

	var beats []analysis.Beat
	for i, in := range inputs {
		w := &stemWork{in: in}
		work[i] = w
		a := in.Audio
		log(fmt.Sprintf("Analysing %s (%s)", in.Name, in.Mode))
		on := analysis.Onsets(a.Samples, a.Rate, onsetOpt)
		if in.Mode == Hits {
			w.hits = analysis.ExtractHits(a.Samples, a.Rate, on)
			w.clusters = analysis.ClusterHits(w.hits, cfg.Similarity, mod.MaxSamples)
		}
		// Every stem's onsets vote for the tempo; drums count double.
		weight := 1.0
		if in.Mode == Hits {
			weight = 2
		}
		for _, o := range on {
			beats = append(beats, analysis.Beat{Time: float64(o) / float64(a.Rate), Weight: weight * attack(a, o)})
		}
	}

	bpm, phase := cfg.BPM, cfg.Phase
	if bpm <= 0 {
		est := analysis.EstimateTempo(beats, 70, 180)
		bpm, phase = est.BPM, est.Phase
		res.Estimated, res.Confidence = true, est.Confidence
		log(fmt.Sprintf("Tempo: %.2f BPM (estimated, first beat at %.3f s)", bpm, phase))
		if est.Confidence < 0.3 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("tempo estimate is uncertain (%.0f%% alignment); set the BPM by hand if the result drifts", 100*est.Confidence))
		}
	}
	timing, err := arrange.NewTiming(bpm, cfg.RowsPerBeat)
	if err != nil {
		return nil, err
	}
	res.Timing, res.Phase = timing, phase
	chunkSec := cfg.ChunkBeats * 60 / bpm

	for _, w := range work {
		if w.in.Mode == Chunks {
			a := w.in.Audio
			w.chunks = analysis.SplitChunks(a.Samples, a.Rate, phase, chunkSec, cfg.Chunk)
		}
	}

	// Share the 31 slots. Chunk stems are packed at the current chunk
	// note; if they need too many slots the note is lowered (which makes
	// slices smaller), then hit stems give up samples.
	chunkNote := cfg.Note
	for {
		slots := 0
		for _, w := range work {
			if w.in.Mode == Chunks {
				packChunks(w, chunkSec, chunkNote)
				slots += len(w.slots)
			} else {
				slots += len(w.clusters)
			}
		}
		if slots <= mod.MaxSamples {
			break
		}
		// Shrink the hit stem with most samples while it has more than 2.
		var big *stemWork
		for _, w := range work {
			if w.in.Mode == Hits && len(w.clusters) > 2 && (big == nil || len(w.clusters) > len(big.clusters)) {
				big = w
			}
		}
		if big != nil {
			big.clusters = analysis.ClusterHits(big.hits, cfg.Similarity, len(big.clusters)-1)
			continue
		}
		if chunkNote > 0 {
			chunkNote--
			continue
		}
		return nil, fmt.Errorf("the stems need %d sample slots even at the lowest quality; ProTracker has 31", slots)
	}
	if chunkNote < cfg.Note {
		res.Warnings = append(res.Warnings, fmt.Sprintf("chunk stems lowered to %s to fit into 31 sample slots", mod.NoteName(chunkNote)))
	}

	// Build sample sources and events. Hit events can be made now; chunk
	// events need the byte offsets known only after rendering.
	var sources []*arrange.SampleSource
	var events []arrange.Event
	for si, w := range work {
		a := w.in.Audio
		w.first = len(sources)
		if w.in.Mode == Chunks {
			sources = append(sources, w.slots...)
			continue
		}
		for ci, c := range w.clusters {
			rep := w.hits[c.Rep]
			audio := arrange.TrimTail(a.Samples[rep.Start:rep.End], a.Rate, -45)
			src := &arrange.SampleSource{
				Name:  sampleName(w.in.Name, ci, len(w.clusters)),
				Audio: audio,
				Rate:  a.Rate,
				Note:  cfg.Note,
				Peak:  dsp.Peak(audio),
			}
			idx := len(sources)
			sources = append(sources, src)
			for _, hi := range c.Hits {
				h := w.hits[hi]
				amp := 0.0
				if rep.Level > 0 {
					amp = h.Level / rep.Level * src.Peak
				}
				events = append(events, arrange.Event{
					Stem:   si,
					Sample: idx,
					Time:   float64(h.Start)/float64(a.Rate) - phase,
					Amp:    amp,
				})
			}
		}
	}

	total, ok := arrange.FitBudget(sources, cfg.Budget, cfg.MinNote)
	res.BudgetOK, res.BudgetNeeded = ok, total
	if !ok {
		res.Warnings = append(res.Warnings, fmt.Sprintf("samples need %d bytes, more than the %d byte budget even at %s", total, cfg.Budget, mod.NoteName(cfg.MinNote)))
	}
	log("Rendering samples")
	rng := rand.New(rand.NewSource(1))
	data := make([][]int8, len(sources))
	starts := make([][]int, len(sources))
	for i, s := range sources {
		data[i], starts[i] = arrange.RenderPacked(s, rng)
	}
	for si, w := range work {
		if w.in.Mode == Chunks {
			events = append(events, chunkEvents(si, w, sources, starts, chunkSec, phase)...)
		}
	}

	log("Arranging patterns")
	title := cfg.Title
	m, rep, err := arrange.Build(sources, data, events, arrange.Options{
		Timing:            timing,
		VolumeStep:        cfg.VolumeStep,
		VelocityTolerance: cfg.VelocityTolerance,
		NoteDelay:         cfg.NoteDelay,
		Title:             title,
	})
	if err != nil {
		return nil, err
	}
	res.Module, res.Report = m, rep

	for si, w := range work {
		s := StemSummary{Name: w.in.Name, Mode: w.in.Mode, Dropped: rep.DroppedByStem[si]}
		if w.in.Mode == Hits {
			s.Events, s.Samples = len(w.hits), len(w.clusters)
		} else {
			s.Samples = len(w.slots)
			for i, c := range w.chunks {
				if !c.Silent {
					s.Events++
					if c.ID == i {
						s.Unique++
					}
				}
			}
		}
		res.Stems = append(res.Stems, s)
	}
	for i, s := range sources {
		res.Samples = append(res.Samples, SampleSummary{
			Name: s.Name, Note: s.Note, Rate: mod.RateForNote(s.Note),
			Bytes: len(data[i]), Volume: m.Samples[i].Volume,
		})
	}
	return res, nil
}

// attack is the peak level in the 30 ms after sample o.
func attack(a *wav.Audio, o int) float64 {
	end := min(len(a.Samples), o+a.Rate*30/1000)
	return dsp.Peak(a.Samples[o:end])
}

// packChunks groups the stem's unique chunks into runs and the runs into
// sample slots so that every chunk start lies within the first 0xFF00
// bytes of its slot (the reach of 9xx) and no slot exceeds 128 KB.
func packChunks(w *stemWork, chunkSec float64, note int) {
	a := w.in.Audio
	rate := mod.RateForNote(note)
	chunkBytes := chunkSec * rate
	maxRun := max(1, int(0xFF00/chunkBytes))
	w.runs = analysis.Runs(w.chunks, maxRun)
	w.loc = map[int]chunkLoc{}
	w.slots, w.slotRuns = nil, nil
	var cur *arrange.SampleSource
	pos := 0.0 // bytes used in the current slot
	for ri, r := range w.runs {
		runBytes := float64(len(r.Chunks)) * chunkBytes
		start := math.Ceil((pos+2)/256) * 256
		if cur == nil || start+runBytes-chunkBytes > 0xFF00 || start+runBytes > mod.MaxSampleBytes {
			cur = &arrange.SampleSource{Rate: a.Rate, Note: note}
			w.slots = append(w.slots, cur)
			w.slotRuns = append(w.slotRuns, nil)
			start = 2
		}
		first, last := w.chunks[r.Chunks[0]], w.chunks[r.Chunks[len(r.Chunks)-1]]
		audio := a.Samples[first.Start:last.End]
		cur.Runs = append(cur.Runs, audio)
		cur.Peak = math.Max(cur.Peak, dsp.Peak(audio))
		slot := len(w.slots) - 1
		w.slotRuns[slot] = append(w.slotRuns[slot], ri)
		for k, ci := range r.Chunks {
			w.loc[ci] = chunkLoc{slot: slot, run: ri, pos: k}
		}
		pos = start + runBytes
	}
	for i, s := range w.slots {
		s.Name = sampleName(w.in.Name, i, len(w.slots))
	}
}

// chunkEvents walks a chunk stem in time and emits a note wherever the
// stored audio does not simply play on: at the start of a phrase, after a
// jump to a repeat, and a cut before silence.
func chunkEvents(si int, w *stemWork, sources []*arrange.SampleSource, starts [][]int, chunkSec, phase float64) []arrange.Event {
	a := w.in.Audio
	var events []arrange.Event
	playing := false
	var last chunkLoc
	lastEvent := -1
	for _, c := range w.chunks {
		t := float64(c.Start)/float64(a.Rate) - phase
		if c.Silent {
			if playing {
				events[lastEvent].Duration = t - events[lastEvent].Time
				events = append(events, arrange.Event{Stem: si, Sample: w.first + last.slot, Time: t, Cut: true})
				playing = false
			}
			continue
		}
		loc := w.loc[c.ID]
		if playing && loc.run == last.run && loc.pos == last.pos+1 {
			last = loc
			continue // the stored audio plays on seamlessly
		}
		sample := w.first + loc.slot
		src := sources[sample]
		// Which run of the slot, and where in it this chunk starts.
		runIdx := 0
		for k, r := range w.slotRuns[loc.slot] {
			if r == loc.run {
				runIdx = k
			}
		}
		run := w.runs[loc.run].Chunks
		stored := w.chunks[run[loc.pos]].Start - w.chunks[run[0]].Start
		off := starts[sample][runIdx] + int(math.Round(float64(stored)/float64(a.Rate)*mod.RateForNote(src.Note)))
		// 9xx works in 256-byte steps; round to the nearest step. Run
		// starts are aligned and therefore exact.
		off = (off + 128) &^ 255
		if off < 256 {
			off = 0
		}
		if playing {
			events[lastEvent].Duration = t - events[lastEvent].Time
		}
		events = append(events, arrange.Event{Stem: si, Sample: sample, Time: t, Amp: src.Peak, Offset: off})
		lastEvent = len(events) - 1
		playing, last = true, loc
	}
	return events
}

func sampleName(stem string, i, n int) string {
	if n == 1 {
		return truncate(stem, 22)
	}
	suffix := fmt.Sprintf(" %d", i+1)
	return truncate(stem, 22-len(suffix)) + suffix
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
