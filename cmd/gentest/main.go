// Command gentest writes synthetic drum stems for trying out stems2mod.
//
//	gentest -bpm 120 -bars 16 -o testdata
//
// It writes kick.wav, snare.wav, hats.wav, drums.wav (the three mixed),
// bass.wav and mix.wav (drums and bass).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"stems2mod/internal/synth"
	"stems2mod/internal/wav"
)

func main() {
	bpm := flag.Float64("bpm", 120, "tempo")
	bars := flag.Int("bars", 16, "length in 4/4 bars")
	dir := flag.String("o", "testdata", "output directory")
	humanize := flag.Float64("humanize", 0.003, "random timing offset in seconds")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	stems := append(synth.Drums(*bpm, *bars, *humanize, 42), synth.Bass(*bpm, *bars))
	// A full mix of everything, as a stand-in for a finished song.
	mix := synth.Stem{Name: "mix", Samples: make([]float64, len(stems[3].Samples))}
	for i := range mix.Samples {
		mix.Samples[i] = stems[3].Samples[i] + 0.4*stems[4].Samples[i]
	}
	stems = append(stems, mix)
	for _, s := range stems {
		p := filepath.Join(*dir, s.Name+".wav")
		if err := wav.WriteFile(p, &wav.Audio{Rate: synth.Rate, Samples: s.Samples}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s (%d hits)\n", p, len(s.Hits))
	}
}
