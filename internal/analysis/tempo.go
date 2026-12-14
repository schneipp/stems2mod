package analysis

import (
	"math"
	"math/cmplx"
)

// Beat is a weighted event time used for tempo estimation.
type Beat struct {
	Time   float64 // seconds
	Weight float64
}

// TempoEstimate is the result of EstimateTempo.
type TempoEstimate struct {
	BPM float64
	// Phase is the time of the first beat-grid line at or before the
	// first event, in seconds (may be negative by less than one beat).
	Phase float64
	// Confidence is the alignment of all events to the beat grid, 0..1.
	Confidence float64
}

// EstimateTempo finds the tempo in [minBPM, maxBPM] whose 16th-note grid
// the events line up with best, and the phase of its beat grid.
//
// For a grid period P every event becomes a unit vector at angle 2πt/P,
// weighted by its level; the length of the vector sum, relative to the
// total weight, measures how well the events sit on the grid, and its
// angle gives the grid phase. The 16th grid is used because nearly every
// event sits on it, which makes the peak sharp. A grid also fits at double
// tempo, so a mild preference for tempos near 120 BPM decides between a
// tempo and its double; slow songs may come out at double tempo, which
// still converts correctly (just with more rows per beat).
//
// Of the four 16th positions in a beat, the one carrying the most weight
// is taken as the beat. Tempos within 0.1 BPM of an integer are snapped to
// it, since DAW projects usually use integer tempos.
func EstimateTempo(events []Beat, minBPM, maxBPM float64) TempoEstimate {
	if len(events) < 4 {
		return TempoEstimate{BPM: 120}
	}
	var total float64
	for _, e := range events {
		total += e.Weight
	}
	align := func(period float64) (float64, float64) {
		var sum complex128
		for _, e := range events {
			sum += complex(e.Weight, 0) * cmplx.Exp(complex(0, 2*math.Pi*e.Time/period))
		}
		return cmplx.Abs(sum) / total, cmplx.Phase(sum)
	}
	sixteenth := func(bpm float64) float64 { r, _ := align(60 / bpm / 4); return r }
	prior := func(bpm float64) float64 {
		o := math.Log2(bpm / 120)
		return math.Exp(-0.5 * o * o)
	}
	best, bestScore := minBPM, -1.0
	for bpm := minBPM; bpm <= maxBPM; bpm += 0.02 {
		if s := sixteenth(bpm) * (0.8 + 0.2*prior(bpm)); s > bestScore {
			best, bestScore = bpm, s
		}
	}
	bestScore = sixteenth(best)
	for bpm := best - 0.03; bpm <= best+0.03; bpm += 0.001 {
		if s := sixteenth(bpm); s > bestScore {
			best, bestScore = bpm, s
		}
	}
	if r := math.Round(best); math.Abs(r-best) < 0.1 && sixteenth(r) > 0.95*bestScore {
		best = r
	}

	beat := 60 / best
	step := beat / 4
	conf, angle := align(step)
	grid := angle / (2 * math.Pi) * step // a 16th-grid line
	// Which of the four 16ths is the beat: the one with the most weight.
	var w [4]float64
	for _, e := range events {
		k := int(math.Round((e.Time-grid)/step)) % 4
		w[(k+4)%4] += e.Weight
	}
	bestK := 0
	for k := range w {
		if w[k] > w[bestK] {
			bestK = k
		}
	}
	phase := grid + float64(bestK)*step
	first := events[0].Time
	for _, e := range events {
		first = math.Min(first, e.Time)
	}
	// Move to the last beat line at or before the first event, allowing a
	// little slack for early hits.
	k := math.Floor((first + step/2 - phase) / beat)
	return TempoEstimate{BPM: best, Phase: phase + k*beat, Confidence: conf}
}
