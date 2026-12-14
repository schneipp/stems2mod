package analysis

import (
	"math"
	"testing"

	"stems2mod/internal/synth"
)

func TestEstimateTempoSynthetic(t *testing.T) {
	for _, bpm := range []float64{95, 120, 128, 140, 174} {
		const offset = 0.317 // song starts a bit after the file does
		var beats []Beat
		for _, s := range synth.Drums(bpm, 8, 0.003, 3)[:3] {
			for _, h := range s.Hits {
				beats = append(beats, Beat{Time: h + offset, Weight: 1})
			}
		}
		est := EstimateTempo(beats, 70, 180)
		got := est.BPM
		// Accept the tempo or its double (an eighth-note grid fits too).
		if math.Abs(got-bpm) > 0.05 && math.Abs(got-2*bpm) > 0.1 {
			t.Errorf("%v BPM: estimated %.3f", bpm, got)
		}
		p := 60 / got
		if d := math.Mod(math.Abs(est.Phase-offset)+p/2, p) - p/2; math.Abs(d) > 0.008 {
			t.Errorf("%v BPM: phase %.4f, want %.4f (mod %.3f)", bpm, est.Phase, offset, p)
		}
		if est.Phase > offset+p/8 {
			t.Errorf("%v BPM: phase %.3f after first event %.3f", bpm, est.Phase, offset)
		}
	}
}
