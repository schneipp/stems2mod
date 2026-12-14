// Command stems2mod converts audio stems exported from a DAW into a
// 4-channel ProTracker module for the Amiga.
//
//	stems2mod -bpm 124 -o song.mod kick.wav snare.wav hats.wav
//
// Stems are given in order of importance: when more than four sounds play
// at once, later stems give way first.
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"stems2mod/internal/analysis"
	"stems2mod/internal/arrange"
	"stems2mod/internal/mod"
	"stems2mod/internal/wav"
)

func main() {
	var (
		bpm       = flag.Float64("bpm", 0, "song tempo in BPM (required, as set in Ableton)")
		out       = flag.String("o", "out.mod", "output module")
		rpb       = flag.Int("rpb", 4, "rows per beat (4 = 16th notes, 64 rows = 4 bars)")
		budget    = flag.Int("budget", 1_000_000, "sample memory budget in bytes (A1200 has 2 MB chip RAM)")
		noteName  = flag.String("note", "C-3", "playback note for samples; sets their rate (C-3 = 16.6 kHz, A-3 = 27.9 kHz)")
		minNote   = flag.String("min-note", "C-2", "lowest note the budget fitter may use (C-2 = 8.3 kHz)")
		threshold = flag.Float64("similarity", 6.0, "dB distance below which hits share a sample; higher = fewer samples")
		sens      = flag.Float64("sensitivity", analysis.DefaultOnsetOptions.Sensitivity, "onset threshold; lower finds more hits")
		volStep   = flag.Int("vol-step", 1, "quantise note volumes to this step (helps pattern reuse)")
		velTol    = flag.Float64("velocity-tolerance", 2.5, "dB range merged into one velocity layer per sample (0 = keep every velocity)")
		delay     = flag.Bool("delay", true, "keep off-grid timing with EDx note delays")
		title     = flag.String("title", "", "module title (default: output file name)")
		preview   = flag.String("preview", "", "also render the module to this WAV with openmpt123, if installed")
		dump      = flag.String("dump-samples", "", "write every chosen sample as WAV into this directory")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: stems2mod -bpm BPM [flags] stem.wav...\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *bpm <= 0 || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	note, err := parseNote(*noteName)
	check(err)
	lowest, err := parseNote(*minNote)
	check(err)
	timing, err := arrange.NewTiming(*bpm, *rpb)
	check(err)
	if *title == "" {
		*title = strings.TrimSuffix(filepath.Base(*out), filepath.Ext(*out))
	}

	type stem struct {
		name     string
		audio    *wav.Audio
		hits     []analysis.Hit
		clusters []analysis.Cluster
		limit    int
	}
	stems := make([]*stem, flag.NArg())
	opt := analysis.DefaultOnsetOptions
	opt.Sensitivity = *sens
	for i, path := range flag.Args() {
		a, err := wav.ReadFile(path)
		check(err)
		s := &stem{name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), audio: a, limit: mod.MaxSamples}
		on := analysis.Onsets(a.Samples, a.Rate, opt)
		s.hits = analysis.ExtractHits(a.Samples, a.Rate, on)
		s.clusters = analysis.ClusterHits(s.hits, *threshold, s.limit)
		stems[i] = s
	}

	// Share the 31 sample slots: shrink the stem with the most samples
	// until everything fits.
	for {
		total, big := 0, stems[0]
		for _, s := range stems {
			total += len(s.clusters)
			if len(s.clusters) > len(big.clusters) {
				big = s
			}
		}
		if total <= mod.MaxSamples {
			break
		}
		big.limit = len(big.clusters) - 1
		big.clusters = analysis.ClusterHits(big.hits, *threshold, big.limit)
	}

	var sources []*arrange.SampleSource
	var events []arrange.Event
	for si, s := range stems {
		for ci, c := range s.clusters {
			rep := s.hits[c.Rep]
			audio := arrange.TrimTail(s.audio.Samples[rep.Start:rep.End], s.audio.Rate, -45)
			src := &arrange.SampleSource{
				Name:  sampleName(s.name, ci, len(s.clusters)),
				Audio: audio,
				Rate:  s.audio.Rate,
				Note:  note,
			}
			for _, v := range audio {
				src.Peak = max(src.Peak, abs(v))
			}
			idx := len(sources)
			sources = append(sources, src)
			for _, hi := range c.Hits {
				h := s.hits[hi]
				amp := 0.0
				if rep.Level > 0 {
					amp = h.Level / rep.Level * src.Peak
				}
				events = append(events, arrange.Event{
					Stem:   si,
					Sample: idx,
					Time:   float64(h.Start) / float64(s.audio.Rate),
					Amp:    amp,
				})
			}
		}
	}
	total, ok := arrange.FitBudget(sources, *budget, lowest)
	if !ok {
		fmt.Fprintf(os.Stderr, "warning: samples need %d bytes, more than the %d byte budget even at %s\n", total, *budget, *minNote)
	}
	rng := rand.New(rand.NewSource(1))
	data := make([][]int8, len(sources))
	for i, s := range sources {
		data[i] = arrange.Render(s, rng)
	}

	m, rep, err := arrange.Build(sources, data, events, arrange.Options{
		Timing:            timing,
		VolumeStep:        *volStep,
		VelocityTolerance: *velTol,
		NoteDelay:         *delay,
		Title:             *title,
	})
	check(err)
	check(m.WriteFile(*out))

	fmt.Printf("%s: %d samples, %d bytes sample memory, %d positions, %d unique patterns\n",
		*out, len(m.Samples), rep.SampleBytes, rep.Positions, rep.UniquePatterns)
	fmt.Printf("timing: %.2f BPM -> speed %d, tempo %d, %d rows per beat", *bpm, timing.Speed, timing.Tempo, *rpb)
	if drift := timing.PlaybackRowSeconds()/timing.RowSeconds() - 1; drift > 0.0005 || drift < -0.0005 {
		fmt.Printf(" (plays %.2f%% %s)", 100*abs(drift), map[bool]string{true: "slower", false: "faster"}[drift > 0])
	}
	fmt.Println()
	for si, s := range stems {
		fmt.Printf("  stem %d %-20s %5d hits -> %2d samples, %d dropped\n", si+1, s.name, len(s.hits), len(s.clusters), rep.DroppedByStem[si])
	}
	for i, s := range sources {
		fmt.Printf("  %2d %-22s %-3s %6.0f Hz %6d bytes  vol %2d\n", i+1, s.Name, mod.NoteName(s.Note), mod.RateForNote(s.Note), len(data[i]), m.Samples[i].Volume)
	}
	fmt.Printf("events: %d placed, %d dropped (channel overflow), %d with note delay\n", rep.Events-rep.Dropped, rep.Dropped, rep.Delayed)

	if *dump != "" {
		check(os.MkdirAll(*dump, 0o755))
		for i, s := range sources {
			f := make([]float64, len(data[i]))
			for k, v := range data[i] {
				f[k] = float64(v) / 128
			}
			p := filepath.Join(*dump, fmt.Sprintf("%02d_%s.wav", i+1, strings.ReplaceAll(s.Name, " ", "_")))
			check(wav.WriteFile(p, &wav.Audio{Rate: int(mod.RateForNote(s.Note)), Samples: f}))
		}
	}
	if *preview != "" {
		cmd := exec.Command("openmpt123", "--batch", "--quiet", "--render", "--force", "--samplerate", "44100", "--no-float", *out)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "preview: openmpt123 failed: %v\n", err)
		} else {
			check(os.Rename(*out+".wav", *preview))
			fmt.Println("preview:", *preview)
		}
	}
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

func parseNote(s string) (int, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != 3 {
		return 0, fmt.Errorf("note %q: use the form C-3 or C#2", s)
	}
	names := map[string]int{"C-": 0, "C#": 1, "D-": 2, "D#": 3, "E-": 4, "F-": 5, "F#": 6, "G-": 7, "G#": 8, "A-": 9, "A#": 10, "B-": 11}
	n, ok := names[s[:2]]
	oct := int(s[2] - '1')
	if !ok || oct < 0 || oct > 2 {
		return 0, fmt.Errorf("note %q: ProTracker notes run from C-1 to B-3", s)
	}
	return oct*12 + n, nil
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "stems2mod:", err)
		os.Exit(1)
	}
}
