// Package wav reads and writes RIFF/WAVE files.
//
// Reading supports PCM 8/16/24/32-bit and IEEE float 32/64-bit, including
// WAVE_FORMAT_EXTENSIBLE, which is what Ableton Live exports. All channels
// are mixed down to mono float64 in the range [-1, 1].
package wav

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// Audio is a mono signal.
type Audio struct {
	Rate    int
	Samples []float64
}

// Duration returns the length in seconds.
func (a *Audio) Duration() float64 { return float64(len(a.Samples)) / float64(a.Rate) }

const (
	fmtPCM        = 1
	fmtFloat      = 3
	fmtExtensible = 0xFFFE
)

// ReadFile reads a WAV file and mixes it to mono.
func ReadFile(path string) (*Audio, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	a, err := Read(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return a, nil
}

// Read parses a WAV stream and mixes it to mono.
func Read(r io.Reader) (*Audio, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return nil, errors.New("not a RIFF/WAVE file")
	}
	var (
		format, channels, bits int
		rate                   int
		haveFmt                bool
	)
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil, errors.New("no data chunk")
			}
			return nil, err
		}
		id := string(ch[0:4])
		size := int64(binary.LittleEndian.Uint32(ch[4:8]))
		switch id {
		case "fmt ":
			buf := make([]byte, size)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			if len(buf) < 16 {
				return nil, errors.New("fmt chunk too short")
			}
			format = int(binary.LittleEndian.Uint16(buf[0:2]))
			channels = int(binary.LittleEndian.Uint16(buf[2:4]))
			rate = int(binary.LittleEndian.Uint32(buf[4:8]))
			bits = int(binary.LittleEndian.Uint16(buf[14:16]))
			if format == fmtExtensible {
				if len(buf) < 26 {
					return nil, errors.New("extensible fmt chunk too short")
				}
				format = int(binary.LittleEndian.Uint16(buf[24:26]))
			}
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, errors.New("data chunk before fmt chunk")
			}
			if channels < 1 {
				return nil, errors.New("invalid channel count")
			}
			buf := make([]byte, size)
			n, err := io.ReadFull(r, buf)
			if err != nil && err != io.ErrUnexpectedEOF {
				return nil, err
			}
			return decode(buf[:n], format, channels, bits, rate)
		default:
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, err
			}
			continue
		}
		if size%2 == 1 {
			io.CopyN(io.Discard, r, 1)
		}
	}
}

func decode(buf []byte, format, channels, bits, rate int) (*Audio, error) {
	bps := bits / 8
	if bps == 0 {
		return nil, fmt.Errorf("unsupported bit depth %d", bits)
	}
	var sample func(b []byte) float64
	switch {
	case format == fmtPCM && bits == 8:
		sample = func(b []byte) float64 { return (float64(b[0]) - 128) / 128 }
	case format == fmtPCM && bits == 16:
		sample = func(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) / 32768 }
	case format == fmtPCM && bits == 24:
		sample = func(b []byte) float64 {
			v := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
			return float64(v) / 8388608
		}
	case format == fmtPCM && bits == 32:
		sample = func(b []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(b))) / 2147483648 }
	case format == fmtFloat && bits == 32:
		sample = func(b []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) }
	case format == fmtFloat && bits == 64:
		sample = func(b []byte) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b)) }
	default:
		return nil, fmt.Errorf("unsupported WAV format %d with %d bits", format, bits)
	}
	frame := bps * channels
	n := len(buf) / frame
	out := make([]float64, n)
	inv := 1 / float64(channels)
	for i := 0; i < n; i++ {
		var s float64
		for c := 0; c < channels; c++ {
			off := i*frame + c*bps
			s += sample(buf[off : off+bps])
		}
		out[i] = s * inv
	}
	return &Audio{Rate: rate, Samples: out}, nil
}

// WriteFile writes a mono 16-bit PCM WAV file.
func WriteFile(path string, a *Audio) error {
	return writePCM(path, a.Rate, a.Samples)
}

// WriteStereoFile writes a 16-bit PCM stereo WAV file.
func WriteStereoFile(path string, rate int, l, r []float64) error {
	return writePCM(path, rate, l, r)
}

// Encode returns a 16-bit PCM WAV file of the given channels in memory.
func Encode(rate int, channels ...[]float64) []byte {
	n := len(channels[0])
	nc := len(channels)
	data := make([]byte, 2*n*nc)
	for i := 0; i < n; i++ {
		for c, ch := range channels {
			v := math.Round(ch[i] * 32767)
			v = math.Max(-32768, math.Min(32767, v))
			binary.LittleEndian.PutUint16(data[2*(i*nc+c):], uint16(int16(v)))
		}
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], fmtPCM)
	binary.LittleEndian.PutUint16(h[22:], uint16(nc))
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*2*nc))
	binary.LittleEndian.PutUint16(h[32:], uint16(2*nc))
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(data)))
	return append(h, data...)
}

func writePCM(path string, rate int, channels ...[]float64) error {
	return os.WriteFile(path, Encode(rate, channels...), 0o644)
}
