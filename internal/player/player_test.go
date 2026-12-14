package player

import (
	"math"
	"testing"

	"stems2mod/internal/mod"
)

func TestRenderTimingAndOffset(t *testing.T) {
	data := make([]int8, 1024)
	for i := 512; i < len(data); i++ {
		data[i] = 100 // silent first half, loud second half
	}
	p := mod.NewPattern()
	p[0][0] = mod.Cell{Note: -1, Effect: 0xF, Param: 120}          // 120 BPM, speed 6: 0.125 s per row
	p[4][1] = mod.Cell{Note: 24, Sample: 1}                        // starts silent
	p[8][2] = mod.Cell{Note: 24, Sample: 1, Effect: 0x9, Param: 2} // starts at byte 512: loud at once
	p[9][0] = mod.Cell{Note: -1, Effect: 0xD}
	m := &mod.Module{Samples: []mod.Sample{{Data: data, Volume: 64}}, Patterns: []*mod.Pattern{p}, Order: []int{0}}
	st := Render(m, Options{Rate: 44100})
	if got, want := float64(len(st.L))/44100, 10*0.125; math.Abs(got-want) > 0.001 {
		t.Errorf("rendered %.4f s, want %.4f (pattern break after row 9)", got, want)
	}
	first := -1
	for i, v := range st.Mono() {
		if math.Abs(v) > 0.01 {
			first = i
			break
		}
	}
	// Channel 2's note at row 4 plays 512 silent bytes at 16574 Hz (31 ms)
	// before it gets loud; channel 3's offset note is loud from row 8 on.
	wantFirst := int((4*0.125 + 512/mod.RateForNote(24)) * 44100)
	if abs(first-wantFirst) > 3 {
		t.Errorf("first sound at sample %d, want %d", first, wantFirst)
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
