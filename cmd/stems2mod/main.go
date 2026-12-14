// Command stems2mod converts audio stems, or a finished mix, into a
// 4-channel ProTracker module for the Amiga.
//
//	stems2mod -bpm 124 -o song.mod kick.wav snare.wav hats.wav bass.wav
//	stems2mod -o song.mod song.mp3          # separates stems with Demucs
//
// Stems are given in order of importance: when more than four sounds play
// at once, later stems give way first. Append :hits or :chunks to a file
// name to choose how it is converted; by default names that sound like
// drums are converted as hits and everything else as chunks.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"stems2mod/internal/app"
	"stems2mod/internal/convert"
	"stems2mod/internal/mod"
)

func main() {
	def := convert.DefaultConfig()
	var (
		bpm       = flag.Float64("bpm", 0, "song tempo in BPM (0 = detect)")
		phase     = flag.Float64("first-beat", 0, "time of the first beat in seconds, used with -bpm")
		out       = flag.String("o", "out.mod", "output module")
		rpb       = flag.Int("rpb", def.RowsPerBeat, "rows per beat (4 = 16th notes, 64 rows = 4 bars)")
		budget    = flag.Int("budget", def.Budget, "sample memory budget in bytes (A1200 has 2 MB chip RAM)")
		noteName  = flag.String("note", mod.NoteName(def.Note), "playback note for samples; sets their rate (C-3 = 16.6 kHz, A-3 = 27.9 kHz)")
		minNote   = flag.String("min-note", mod.NoteName(def.MinNote), "lowest note the budget fitter may use (C-2 = 8.3 kHz)")
		threshold = flag.Float64("similarity", def.Similarity, "dB distance below which hits share a sample; higher = fewer samples")
		sens      = flag.Float64("sensitivity", def.Sensitivity, "onset threshold; lower finds more hits")
		velTol    = flag.Float64("velocity-tolerance", def.VelocityTolerance, "dB range merged into one velocity layer per sample (0 = keep every velocity)")
		delay     = flag.Bool("delay", def.NoteDelay, "keep off-grid timing with EDx note delays")
		chunk     = flag.Float64("chunk-beats", def.ChunkBeats, "length of a chunk in beats for chunk stems")
		chunkSim  = flag.Float64("chunk-similarity", def.Chunk.Similarity, "correlation (0..1) above which two chunks count as a repeat")
		title     = flag.String("title", "", "module title (default: output file name)")
		model     = flag.String("demucs-model", "htdemucs", "Demucs model for MP3 input (htdemucs_ft is better but 4x slower)")
		stemsDir  = flag.String("stems-dir", "", "where separated stems go (default: next to the output)")
		preview   = flag.String("preview", "", "also render the module to this WAV with openmpt123, if installed")
		dump      = flag.String("dump-samples", "", "write every chosen sample as WAV into this directory")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: stems2mod [flags] stem.wav[:hits|:chunks]... | song.mp3\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	cfg := def
	cfg.BPM, cfg.Phase, cfg.RowsPerBeat, cfg.Budget = *bpm, *phase, *rpb, *budget
	cfg.Similarity, cfg.Sensitivity, cfg.VelocityTolerance = *threshold, *sens, *velTol
	cfg.NoteDelay, cfg.ChunkBeats, cfg.Chunk.Similarity = *delay, *chunk, *chunkSim
	var err error
	cfg.Note, err = mod.ParseNote(*noteName)
	check(err)
	cfg.MinNote, err = mod.ParseNote(*minNote)
	check(err)
	cfg.Title = *title
	if cfg.Title == "" {
		cfg.Title = strings.TrimSuffix(filepath.Base(*out), filepath.Ext(*out))
	}

	job := app.Job{
		Files:       flag.Args(),
		Output:      *out,
		Config:      cfg,
		DemucsModel: *model,
		StemsDir:    *stemsDir,
		Preview:     *preview,
		DumpDir:     *dump,
	}
	res, err := app.Run(context.Background(), job, func(s string) { fmt.Fprintln(os.Stderr, s) })
	check(err)
	fmt.Print(app.Summary(res))
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "stems2mod:", err)
		os.Exit(1)
	}
}
