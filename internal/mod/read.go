package mod

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
)

// ReadFile parses a 4-channel 31-sample module (M.K., M!K!, FLT4, 4CHN).
func ReadFile(path string) (*Module, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// Parse reads a module from memory.
func Parse(b []byte) (*Module, error) {
	if len(b) < 1084 {
		return nil, fmt.Errorf("too short for a module")
	}
	switch sig := string(b[1080:1084]); sig {
	case "M.K.", "M!K!", "FLT4", "4CHN":
	default:
		return nil, fmt.Errorf("unsupported module type %q (need a 4-channel 31-sample MOD)", sig)
	}
	m := &Module{Title: cstr(b[0:20])}
	lengths := make([]int, MaxSamples)
	for i := 0; i < MaxSamples; i++ {
		h := b[20+30*i : 50+30*i]
		ft := int(h[24] & 0x0F)
		if ft > 7 {
			ft -= 16
		}
		lengths[i] = 2 * int(binary.BigEndian.Uint16(h[22:]))
		m.Samples = append(m.Samples, Sample{
			Name:       cstr(h[0:22]),
			Volume:     min(64, int(h[25])),
			Finetune:   ft,
			LoopStart:  2 * int(binary.BigEndian.Uint16(h[26:])),
			LoopLength: 2 * int(binary.BigEndian.Uint16(h[28:])),
		})
	}
	songLen := int(b[950])
	if songLen < 1 || songLen > MaxOrders {
		return nil, fmt.Errorf("invalid song length %d", songLen)
	}
	numPat := 0
	for i := 0; i < MaxOrders; i++ {
		numPat = max(numPat, int(b[952+i])+1)
	}
	for i := 0; i < songLen; i++ {
		m.Order = append(m.Order, int(b[952+i]))
	}
	off := 1084
	if len(b) < off+numPat*1024 {
		return nil, fmt.Errorf("file ends inside the patterns")
	}
	for p := 0; p < numPat; p++ {
		pat := NewPattern()
		for r := 0; r < Rows; r++ {
			for c := 0; c < Channels; c++ {
				d := b[off : off+4]
				off += 4
				period := int(d[0]&0x0F)<<8 | int(d[1])
				cell := Cell{
					Note:   noteForPeriod(period),
					Sample: int(d[0]&0xF0) | int(d[2]>>4),
					Effect: d[2] & 0x0F,
					Param:  d[3],
				}
				pat[r][c] = cell
			}
		}
		m.Patterns = append(m.Patterns, pat)
	}
	for i := range m.Samples {
		n := min(lengths[i], len(b)-off)
		data := make([]int8, max(0, n))
		for k := range data {
			data[k] = int8(b[off+k])
		}
		off += max(0, n)
		m.Samples[i].Data = data
	}
	// Drop trailing empty sample slots.
	for len(m.Samples) > 0 && len(m.Samples[len(m.Samples)-1].Data) == 0 && m.Samples[len(m.Samples)-1].Name == "" {
		m.Samples = m.Samples[:len(m.Samples)-1]
	}
	return m, nil
}

// noteForPeriod maps a period to the nearest note, or -1 for none.
func noteForPeriod(p int) int {
	if p == 0 {
		return -1
	}
	best, bd := 0, 1<<30
	for i, q := range Periods {
		if d := abs(q - p); d < bd {
			best, bd = i, d
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func cstr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
