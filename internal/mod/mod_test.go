package mod

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestWriteLayout(t *testing.T) {
	p := NewPattern()
	p[0][0] = Cell{Note: 24, Sample: 17, Effect: 0xC, Param: 0x20} // C-3, sample > 15 uses the high nibble
	m := &Module{
		Title:    "test",
		Samples:  []Sample{{Name: "a", Data: make([]int8, 100), Volume: 64}, {Name: "b", Data: make([]int8, 31), Volume: 10}},
		Patterns: []*Pattern{p},
		Order:    []int{0, 0, 0},
	}
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if want := 1084 + 1024 + 100 + 30; len(b) != want {
		t.Fatalf("file is %d bytes, want %d", len(b), want)
	}
	if string(b[1080:1084]) != "M.K." {
		t.Errorf("signature %q", b[1080:1084])
	}
	if b[950] != 3 || b[951] != 127 {
		t.Errorf("song length/restart = %d/%d", b[950], b[951])
	}
	// sample 2 header: length in words, volume
	h := b[20+30 : 20+60]
	if l := binary.BigEndian.Uint16(h[22:]); l != 15 {
		t.Errorf("sample 2 length %d words, want 15", l)
	}
	if h[25] != 10 {
		t.Errorf("sample 2 volume %d", h[25])
	}
	if lp := binary.BigEndian.Uint16(h[28:]); lp != 1 {
		t.Errorf("one-shot loop length %d, want 1", lp)
	}
	cell := b[1084:1088]
	if cell[0] != 0x10 || cell[1] != 214 || cell[2] != 0x1C || cell[3] != 0x20 {
		t.Errorf("cell bytes % x", cell)
	}
}

func TestValidateRejectsTooManyOrders(t *testing.T) {
	m := &Module{Patterns: []*Pattern{NewPattern()}, Order: make([]int, 129)}
	if err := m.Write(&bytes.Buffer{}); err == nil {
		t.Error("expected an error for 129 order positions")
	}
}

func TestParseRoundTrip(t *testing.T) {
	p := NewPattern()
	p[3][2] = Cell{Note: 35, Sample: 2, Effect: 0x9, Param: 0x10}
	m := &Module{
		Title:    "round",
		Samples:  []Sample{{Name: "a", Data: []int8{0, 0, 5, -5}, Volume: 64}, {Name: "b", Data: make([]int8, 8), Volume: 3, LoopStart: 2, LoopLength: 4}},
		Patterns: []*Pattern{NewPattern(), p},
		Order:    []int{1, 0, 1},
	}
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "round" || len(got.Samples) != 2 || len(got.Patterns) != 2 || len(got.Order) != 3 {
		t.Fatalf("parsed %q, %d samples, %d patterns, %d orders", got.Title, len(got.Samples), len(got.Patterns), len(got.Order))
	}
	if *got.Patterns[1] != *p {
		t.Error("pattern differs after round trip")
	}
	if s := got.Samples[1]; s.Volume != 3 || s.LoopStart != 2 || s.LoopLength != 4 || len(s.Data) != 8 {
		t.Errorf("sample 2 = %+v", s)
	}
	if got.Samples[0].Data[2] != 5 || got.Samples[0].Data[3] != -5 {
		t.Error("sample data differs")
	}
}
