// Package mod builds and writes 4-channel ProTracker (M.K.) module files.
package mod

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	Channels       = 4
	Rows           = 64
	MaxSamples     = 31
	MaxSampleBytes = 131070 // 65535 words
	MaxOrders      = 128
	MaxPatternsMK  = 64  // "M.K." limit, what every replayer supports
	MaxPatterns    = 100 // "M!K!" limit (ProTracker 2.3)
	// PALClock is the Paula clock on PAL machines (A500/A1200); the replay
	// rate of a sample is PALClock / period.
	PALClock = 3546895.0
)

// Periods holds the ProTracker period table for finetune 0, C-1 .. B-3.
var Periods = [36]int{
	856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
	428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
	214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113,
}

var noteNames = [12]string{"C-", "C#", "D-", "D#", "E-", "F-", "F#", "G-", "G#", "A-", "A#", "B-"}

// NoteName returns the tracker name (e.g. "C-2") of a note index 0..35.
func NoteName(n int) string { return fmt.Sprintf("%s%d", noteNames[n%12], n/12+1) }

// RateForNote returns the playback rate in Hz of a sample played at note n.
func RateForNote(n int) float64 { return PALClock / float64(Periods[n]) }

// Sample is one instrument slot. Data is signed 8-bit audio.
type Sample struct {
	Name       string
	Data       []int8
	Volume     int // 0..64
	Finetune   int // -8..7
	LoopStart  int // bytes, even
	LoopLength int // bytes, even; 0 or 2 = no loop
}

// Cell is one channel in one row. Note is -1 for "no note", otherwise 0..35.
// Sample is 0 for "no sample", otherwise 1..31.
type Cell struct {
	Note   int
	Sample int
	Effect byte
	Param  byte
}

// Empty returns a cell without note, sample or effect.
func Empty() Cell { return Cell{Note: -1} }

// Pattern is 64 rows of 4 channels.
type Pattern [Rows][Channels]Cell

// NewPattern returns a pattern of empty cells.
func NewPattern() *Pattern {
	p := new(Pattern)
	for r := range p {
		for c := range p[r] {
			p[r][c] = Empty()
		}
	}
	return p
}

// Module is a complete song.
type Module struct {
	Title    string
	Samples  []Sample // up to 31
	Patterns []*Pattern
	Order    []int
}

// SampleBytes returns the total sample memory used.
func (m *Module) SampleBytes() int {
	n := 0
	for _, s := range m.Samples {
		n += len(s.Data) &^ 1
	}
	return n
}

func (m *Module) validate() error {
	if len(m.Samples) > MaxSamples {
		return fmt.Errorf("%d samples, max %d", len(m.Samples), MaxSamples)
	}
	if len(m.Order) == 0 || len(m.Order) > MaxOrders {
		return fmt.Errorf("%d order positions, must be 1..%d", len(m.Order), MaxOrders)
	}
	if len(m.Patterns) > MaxPatterns {
		return fmt.Errorf("%d patterns, max %d", len(m.Patterns), MaxPatterns)
	}
	for _, o := range m.Order {
		if o < 0 || o >= len(m.Patterns) {
			return fmt.Errorf("order references missing pattern %d", o)
		}
	}
	for i, s := range m.Samples {
		if len(s.Data) > MaxSampleBytes {
			return fmt.Errorf("sample %d is %d bytes, max %d", i+1, len(s.Data), MaxSampleBytes)
		}
		if s.Volume < 0 || s.Volume > 64 {
			return fmt.Errorf("sample %d volume %d out of range", i+1, s.Volume)
		}
	}
	for pi, p := range m.Patterns {
		for r := range p {
			for c, cell := range p[r] {
				if cell.Note >= len(Periods) || cell.Sample < 0 || cell.Sample > MaxSamples {
					return fmt.Errorf("pattern %d row %d channel %d: invalid cell %+v", pi, r, c, cell)
				}
			}
		}
	}
	return nil
}

// WriteFile writes the module to path.
func (m *Module) WriteFile(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := m.Write(f); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Write serialises the module in ProTracker format.
func (m *Module) Write(w io.Writer) error {
	if err := m.validate(); err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	bw.Write(fixed(m.Title, 20))
	for i := 0; i < MaxSamples; i++ {
		var s Sample
		if i < len(m.Samples) {
			s = m.Samples[i]
		}
		length := len(s.Data) / 2
		bw.Write(fixed(s.Name, 22))
		binary.Write(bw, binary.BigEndian, uint16(length))
		bw.WriteByte(byte(s.Finetune) & 0x0F)
		bw.WriteByte(byte(s.Volume))
		loopStart, loopLen := s.LoopStart/2, s.LoopLength/2
		if loopLen < 1 {
			loopStart, loopLen = 0, 1
		}
		binary.Write(bw, binary.BigEndian, uint16(loopStart))
		binary.Write(bw, binary.BigEndian, uint16(loopLen))
	}
	bw.WriteByte(byte(len(m.Order)))
	bw.WriteByte(127)
	var order [MaxOrders]byte
	for i, o := range m.Order {
		order[i] = byte(o)
	}
	bw.Write(order[:])
	if len(m.Patterns) > MaxPatternsMK {
		bw.WriteString("M!K!")
	} else {
		bw.WriteString("M.K.")
	}
	for _, p := range m.Patterns {
		for r := range p {
			for _, c := range p[r] {
				period := 0
				if c.Note >= 0 {
					period = Periods[c.Note]
				}
				bw.WriteByte(byte(c.Sample&0xF0) | byte(period>>8&0x0F))
				bw.WriteByte(byte(period))
				bw.WriteByte(byte(c.Sample&0x0F)<<4 | c.Effect&0x0F)
				bw.WriteByte(c.Param)
			}
		}
	}
	for _, s := range m.Samples {
		data := s.Data[:len(s.Data)&^1]
		for _, v := range data {
			bw.WriteByte(byte(v))
		}
	}
	return bw.Flush()
}

func fixed(s string, n int) []byte {
	b := make([]byte, n)
	copy(b, s)
	return b
}

// ParseNote reads a tracker note name such as "C-3" or "C#2".
func ParseNote(s string) (int, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != 3 {
		return 0, fmt.Errorf("note %q: use the form C-3 or C#2", s)
	}
	for i, n := range noteNames {
		if s[:2] == n {
			oct := int(s[2] - '1')
			if oct < 0 || oct > 2 {
				break
			}
			return oct*12 + i, nil
		}
	}
	return 0, fmt.Errorf("note %q: ProTracker notes run from C-1 to B-3", s)
}
