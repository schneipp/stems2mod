// Package audio loads audio files of any supported format as mono signals.
package audio

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hajimehoshi/go-mp3"

	"stems2mod/internal/wav"
)

// Load reads a WAV or MP3 file and mixes it to mono.
func Load(path string) (*wav.Audio, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return loadMP3(path)
	case ".wav", ".wave":
		return wav.ReadFile(path)
	default:
		return nil, fmt.Errorf("%s: unsupported file type (use WAV or MP3)", path)
	}
}

// IsMix reports whether a file is treated as a full mix that needs stem
// separation before conversion, rather than as a stem.
func IsMix(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".mp3")
}

func loadMP3(path string) (*wav.Audio, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d, err := mp3.NewDecoder(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// go-mp3 always yields 16-bit little-endian stereo.
	raw, err := io.ReadAll(d)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	n := len(raw) / 4
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		l := int16(binary.LittleEndian.Uint16(raw[4*i:]))
		r := int16(binary.LittleEndian.Uint16(raw[4*i+2:]))
		out[i] = (float64(l) + float64(r)) / 65536
	}
	return &wav.Audio{Rate: d.SampleRate(), Samples: out}, nil
}
