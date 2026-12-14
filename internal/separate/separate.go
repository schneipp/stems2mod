// Package separate splits a full mix into stems with a source-separation
// model. The Separator interface keeps the backend replaceable: today an
// external Demucs install, later an embedded ONNX model.
package separate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Stem is one separated track on disk.
type Stem struct {
	Name string // drums, bass, vocals, other
	Path string
}

// Separator splits a mix into stems.
type Separator interface {
	// Name identifies the backend in messages.
	Name() string
	// Check reports why the backend cannot run, or nil if it can.
	Check() error
	// Separate writes stems for input into outDir and returns them in
	// order of importance for the module (drums first). progress receives
	// human-readable status lines and may be nil.
	Separate(ctx context.Context, input, outDir string, progress func(string)) ([]Stem, error)
}

// Order is the priority of Demucs' four sources on the Amiga's channels.
var Order = []string{"drums", "bass", "vocals", "other"}

// Extra are sources only some models produce (htdemucs_6s), placed after
// Order.
var Extra = []string{"guitar", "piano"}

// Demucs runs Meta's Demucs (pip install demucs) as an external program.
type Demucs struct {
	Model string // e.g. htdemucs (default), htdemucs_ft (better, 4x slower)
	// Command overrides how Demucs is started, e.g. {"python3", "-m",
	// "demucs"}. Empty means: "demucs" on PATH, else python3/python -m demucs.
	Command []string
}

func (d *Demucs) Name() string { return "Demucs (" + d.model() + ")" }

func (d *Demucs) model() string {
	if d.Model == "" {
		return "htdemucs"
	}
	return d.Model
}

// ErrNotInstalled is returned when no Demucs installation is found.
var ErrNotInstalled = errors.New("Demucs not found: install Python 3 and run `pip install demucs`")

func (d *Demucs) command() ([]string, error) {
	if len(d.Command) > 0 {
		return d.Command, nil
	}
	if p, err := exec.LookPath("demucs"); err == nil {
		return []string{p}, nil
	}
	for _, py := range []string{"python3", "python"} {
		p, err := exec.LookPath(py)
		if err != nil {
			continue
		}
		if exec.Command(p, "-c", "import demucs").Run() == nil {
			return []string{p, "-m", "demucs"}, nil
		}
	}
	return nil, ErrNotInstalled
}

func (d *Demucs) Check() error {
	_, err := d.command()
	return err
}

func (d *Demucs) Separate(ctx context.Context, input, outDir string, progress func(string)) ([]Stem, error) {
	cmdline, err := d.command()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	args := append(append([]string(nil), cmdline[1:]...),
		"-n", d.model(),
		"-o", outDir,
		"--filename", "{stem}.{ext}",
		input)
	cmd := exec.CommandContext(ctx, cmdline[0], args...)
	// Demucs reports progress on stderr with carriage returns.
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = cmd.Stderr
	var tail []string
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(stderr)
	sc.Split(scanLinesCR)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		tail = append(tail, line)
		if len(tail) > 8 {
			tail = tail[1:]
		}
		if progress != nil {
			progress(line)
		}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("demucs failed: %w\n%s", err, strings.Join(tail, "\n"))
	}
	dir := filepath.Join(outDir, d.model())
	var stems []Stem
	for _, name := range Order {
		p := filepath.Join(dir, name+".wav")
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("demucs did not write %s", p)
		}
		stems = append(stems, Stem{Name: name, Path: p})
	}
	// The six-source model adds guitar and piano.
	for _, name := range Extra {
		p := filepath.Join(dir, name+".wav")
		if _, err := os.Stat(p); err == nil {
			stems = append(stems, Stem{Name: name, Path: p})
		}
	}
	return stems, nil
}

// scanLinesCR splits on \n and \r, so progress bars arrive line by line.
func scanLinesCR(data []byte, atEOF bool) (int, []byte, error) {
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
