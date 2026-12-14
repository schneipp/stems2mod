package analysis

import (
	"math"
	"testing"

	"stems2mod/internal/synth"
)

// match counts detected onsets within tol seconds of a true hit.
func match(truth []float64, got []int, rate int, tol float64) (hit, extra int) {
	used := make([]bool, len(got))
	for _, t := range truth {
		for i, g := range got {
			if !used[i] && math.Abs(float64(g)/float64(rate)-t) <= tol {
				used[i] = true
				hit++
				break
			}
		}
	}
	return hit, len(got) - hit
}

func TestOnsetsFindSyntheticHits(t *testing.T) {
	for _, s := range synth.Drums(120, 16, 0.003, 7)[:3] {
		got := Onsets(s.Samples, synth.Rate, DefaultOnsetOptions)
		hit, extra := match(s.Hits, got, synth.Rate, 0.008)
		t.Logf("%s: %d/%d found, %d extra", s.Name, hit, len(s.Hits), extra)
		// A soft closed hat right after an equally loud open hat of the same
		// spectrum is not separable by level; it stays inside the open hat
		// sample. Allow 5 % misses but no false onsets.
		if float64(hit) < 0.95*float64(len(s.Hits)) || extra != 0 {
			t.Errorf("%s: found %d of %d hits with %d false onsets", s.Name, hit, len(s.Hits), extra)
		}
	}
}

func TestClusterSeparatesDrums(t *testing.T) {
	want := map[string]int{"kick": 1, "snare": 1, "hats": 2} // hats: closed and open
	for _, s := range synth.Drums(120, 16, 0.003, 7)[:3] {
		on := Onsets(s.Samples, synth.Rate, DefaultOnsetOptions)
		hits := ExtractHits(s.Samples, synth.Rate, on)
		cl := ClusterHits(hits, 6, 31)
		t.Logf("%s: %d clusters", s.Name, len(cl))
		if len(cl) != want[s.Name] {
			t.Errorf("%s: %d clusters, want %d", s.Name, len(cl), want[s.Name])
		}
	}
}
