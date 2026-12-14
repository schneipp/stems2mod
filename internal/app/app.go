// Package app runs a complete conversion job (separate, analyse, write,
// preview) for the command line and the GUI.
package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"stems2mod/internal/audio"
	"stems2mod/internal/convert"
	"stems2mod/internal/mod"
	"stems2mod/internal/separate"
	"stems2mod/internal/wav"
)

// Job is one conversion.
type Job struct {
	// Files are stems in order of importance, optionally suffixed with
	// ":hits" or ":chunks". A single MP3 is a full mix and is separated.
	Files  []string
	Output string
	Config convert.Config
	// Separate forces stem separation of a single input file.
	Separate    bool
	DemucsModel string
	StemsDir    string // default: <output>_stems
	Preview     string // WAV path for an openmpt123 render, or ""
	DumpDir     string // directory for the samples as WAV, or ""
}

// Result is a finished job.
type Result struct {
	*convert.Result
	Output  string
	Preview string
	Stems   []string // files that were converted (after separation)
}

// Stem is a file with its conversion mode.
type Stem struct {
	Path string
	Mode convert.Mode
}

// ParseStem splits "file.wav:chunks" into path and mode. Without a suffix
// the mode is guessed from the file name.
func ParseStem(arg string) Stem {
	if i := strings.LastIndex(arg, ":"); i > 0 {
		if m, err := convert.ParseMode(arg[i+1:]); err == nil {
			return Stem{Path: arg[:i], Mode: m}
		}
	}
	return Stem{Path: arg, Mode: convert.GuessMode(arg)}
}

// NeedsSeparation reports whether the job starts from a full mix.
func (j Job) NeedsSeparation() bool {
	if len(j.Files) != 1 {
		return false
	}
	s := ParseStem(j.Files[0])
	return j.Separate || (audio.IsMix(s.Path) && s.Path == j.Files[0])
}

// Run executes the job. log receives progress lines.
func Run(ctx context.Context, j Job, log func(string)) (*Result, error) {
	if log == nil {
		log = func(string) {}
	}
	var stems []Stem
	if j.NeedsSeparation() {
		dir := j.StemsDir
		if dir == "" {
			dir = strings.TrimSuffix(j.Output, filepath.Ext(j.Output)) + "_stems"
		}
		sep := &separate.Demucs{Model: j.DemucsModel}
		if err := sep.Check(); err != nil {
			return nil, err
		}
		log("Separating stems with " + sep.Name() + " (this takes a while)")
		out, err := sep.Separate(ctx, ParseStem(j.Files[0]).Path, dir, log)
		if err != nil {
			return nil, err
		}
		for _, s := range out {
			mode := convert.Chunks
			if s.Name == "drums" {
				mode = convert.Hits
			}
			stems = append(stems, Stem{Path: s.Path, Mode: mode})
		}
	} else {
		for _, f := range j.Files {
			stems = append(stems, ParseStem(f))
		}
	}

	var inputs []convert.Input
	var names []string
	for _, s := range stems {
		log("Loading " + s.Path)
		a, err := audio.Load(s.Path)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(s.Path), filepath.Ext(s.Path))
		inputs = append(inputs, convert.Input{Name: name, Audio: a, Mode: s.Mode})
		names = append(names, s.Path)
	}
	cr, err := convert.Convert(inputs, j.Config, log)
	if err != nil {
		return nil, err
	}
	if err := cr.Module.WriteFile(j.Output); err != nil {
		return nil, err
	}
	res := &Result{Result: cr, Output: j.Output, Stems: names}
	if j.DumpDir != "" {
		if err := dumpSamples(cr.Module, j.DumpDir); err != nil {
			return nil, err
		}
	}
	if j.Preview != "" {
		log("Rendering preview")
		if err := Render(j.Output, j.Preview); err != nil {
			cr.Warnings = append(cr.Warnings, "preview: "+err.Error())
		} else {
			res.Preview = j.Preview
		}
	}
	return res, nil
}

// Render plays a module into a 16-bit WAV file with openmpt123.
func Render(module, wavPath string) error {
	p, err := exec.LookPath("openmpt123")
	if err != nil {
		return fmt.Errorf("openmpt123 not installed")
	}
	out, err := exec.Command(p, "--batch", "--quiet", "--render", "--force", "--samplerate", "44100", "--no-float", module).CombinedOutput()
	if err != nil {
		return fmt.Errorf("openmpt123: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return os.Rename(module+".wav", wavPath)
}

func dumpSamples(m *mod.Module, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for i, s := range m.Samples {
		f := make([]float64, len(s.Data))
		for k, v := range s.Data {
			f[k] = float64(v) / 128
		}
		// Samples are stored at their playback rate, which is not in the
		// module; C-3 is a fair rate to listen at.
		p := filepath.Join(dir, fmt.Sprintf("%02d_%s.wav", i+1, strings.ReplaceAll(s.Name, " ", "_")))
		if err := wav.WriteFile(p, &wav.Audio{Rate: int(mod.RateForNote(24)), Samples: f}); err != nil {
			return err
		}
	}
	return nil
}

// Summary formats a result for people.
func Summary(r *Result) string {
	var b strings.Builder
	rep, t := r.Report, r.Timing
	fmt.Fprintf(&b, "%s: %d samples, %d bytes sample memory, %d positions, %d unique patterns\n",
		r.Output, len(r.Module.Samples), rep.SampleBytes, rep.Positions, rep.UniquePatterns)
	how := "given"
	if r.Estimated {
		how = fmt.Sprintf("detected, first beat at %.3f s", r.Phase)
	}
	fmt.Fprintf(&b, "timing: %.2f BPM (%s) -> speed %d, tempo %d, %d rows per beat", t.BPM, how, t.Speed, t.Tempo, t.RowsPerBeat)
	if drift := t.PlaybackRowSeconds()/t.RowSeconds() - 1; drift > 0.0005 || drift < -0.0005 {
		dir := "faster"
		if drift > 0 {
			dir = "slower"
		}
		fmt.Fprintf(&b, " (plays %.2f%% %s)", 100*max(drift, -drift), dir)
	}
	b.WriteString("\n")
	for i, s := range r.Result.Stems {
		if s.Mode == convert.Hits {
			fmt.Fprintf(&b, "  stem %d %-18s hits    %5d hits   -> %2d samples, %d dropped\n", i+1, s.Name, s.Events, s.Samples, s.Dropped)
		} else {
			fmt.Fprintf(&b, "  stem %d %-18s chunks  %5d chunks -> %d stored in %d samples, %d dropped\n", i+1, s.Name, s.Events, s.Unique, s.Samples, s.Dropped)
		}
	}
	for i, s := range r.Samples {
		fmt.Fprintf(&b, "  %2d %-22s %-3s %6.0f Hz %6d bytes  vol %2d\n", i+1, s.Name, mod.NoteName(s.Note), s.Rate, s.Bytes, s.Volume)
	}
	fmt.Fprintf(&b, "events: %d placed, %d dropped (channel overflow), %d with note delay\n", rep.Events-rep.Dropped, rep.Dropped, rep.Delayed)
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	if r.Preview != "" {
		fmt.Fprintf(&b, "preview: %s\n", r.Preview)
	}
	return b.String()
}
