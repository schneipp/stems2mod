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
