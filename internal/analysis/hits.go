package analysis

import (
	"math"
	"sort"

	"stems2mod/internal/dsp"
)

// Hit is one detected sound event in a stem.
type Hit struct {
	Start, End int       // sample range in the stem, End is the next onset
	Level      float64   // peak amplitude of the attack
	Feature    []float64 // level-independent timbre fingerprint
	Cluster    int
}

// Cluster is a group of hits that will share one sample.
type Cluster struct {
	Hits     []int // indices into the hit slice
	Centroid []float64
	Rep      int // index of the hit used as the sample
}

const (
	featureBands  = 20
	featureFrames = 4
	featureSize   = 512
	attackTime    = 0.03 // seconds used for Level
	maxHitTime    = 2.0  // hard cap on a single hit's length
)

// ExtractHits cuts x at the onsets and fingerprints every hit.
func ExtractHits(x []float64, rate int, onsets []int) []Hit {
	hits := make([]Hit, 0, len(onsets))
	for i, on := range onsets {
		end := len(x)
		if i+1 < len(onsets) {
			end = onsets[i+1]
		}
		end = min(end, on+int(maxHitTime*float64(rate)))
		seg := x[on:end]
		att := seg[:min(len(seg), int(attackTime*float64(rate)))]
		hits = append(hits, Hit{
			Start:   on,
			End:     end,
			Level:   dsp.Peak(att),
			Feature: fingerprint(seg, rate),
		})
	}
	return hits
}

// fingerprint returns log band energies of the first few frames of a hit,
// with the overall level removed so that loud and soft hits of the same
// drum land close together.
func fingerprint(seg []float64, rate int) []float64 {
	hop := featureSize / 2
	need := hop*(featureFrames-1) + featureSize
	buf := make([]float64, need)
	copy(buf, seg)
	s := dsp.ComputeSTFT(buf, rate, featureSize, hop)
	edges := bandEdges(rate)
	f := make([]float64, 0, featureBands*featureFrames)
	for fr := 0; fr < featureFrames; fr++ {
		mag := s.Mag[min(fr, len(s.Mag)-1)]
		for b := 0; b < featureBands; b++ {
			var e float64
			for k := edges[b]; k < edges[b+1]; k++ {
				e += mag[k] * mag[k]
			}
			f = append(f, 10*math.Log10(e+1e-10))
		}
	}
	// Bands far below the strongest one carry no timbre, only noise; clamp
	// them so silence-vs-almost-silence does not dominate the distance.
	top := math.Inf(-1)
	for _, v := range f {
		top = math.Max(top, v)
	}
	var mean float64
	for i, v := range f {
		f[i] = math.Max(v, top-50)
		mean += f[i]
	}
	mean /= float64(len(f))
	for i := range f {
		f[i] -= mean
	}
	return append(f, decayShape(seg, rate)...)
}

// decayWindows are the time ranges (seconds) whose level, relative to the
// attack, describes how a hit rings out: an open and a closed hi-hat share
// their attack spectrum but not their decay.
var decayWindows = [][2]float64{{0.03, 0.06}, {0.06, 0.1}, {0.1, 0.16}, {0.16, 0.25}}

// decayWeight makes each decay value count like several spectral bands.
const decayWeight = 12

func decayShape(seg []float64, rate int) []float64 {
	at := func(a, b float64) []float64 {
		lo, hi := int(a*float64(rate)), int(b*float64(rate))
		if lo >= len(seg) {
			return nil
		}
		return seg[lo:min(hi, len(seg))]
	}
	ref := dsp.DB(dsp.RMS(at(0, 0.03)))
	out := make([]float64, 0, len(decayWindows)*decayWeight)
	for _, w := range decayWindows {
		// A window the next hit cuts into is unknown (NaN), not silent:
		// the distance ignores it.
		v := math.NaN()
		if part := at(w[0], w[1]); len(part) == int((w[1]-w[0])*float64(rate)) {
			v = math.Max(dsp.DB(dsp.RMS(part))-ref, -50)
		}
		for k := 0; k < decayWeight; k++ {
			out = append(out, v)
		}
	}
	return out
}

// bandEdges splits 40 Hz .. 16 kHz into log-spaced FFT bin ranges.
func bandEdges(rate int) []int {
	edges := make([]int, featureBands+1)
	lo, hi := 40.0, math.Min(16000, float64(rate)/2)
	binHz := float64(rate) / featureSize
	for i := range edges {
		hz := lo * math.Pow(hi/lo, float64(i)/featureBands)
		edges[i] = int(math.Round(hz / binHz))
		if i > 0 && edges[i] <= edges[i-1] {
			edges[i] = edges[i-1] + 1
		}
	}
	return edges
}

// dist is the RMS difference over the dimensions both vectors know.
func dist(a, b []float64) float64 {
	var s float64
	n := 0
	for i := range a {
		d := a[i] - b[i]
		if math.IsNaN(d) {
			continue
		}
		s += d * d
		n++
	}
	if n == 0 {
		return 0
	}
	return math.Sqrt(s / float64(n))
}

// ClusterHits groups hits whose fingerprints differ by less than threshold
// (RMS difference in dB). If more than maxClusters groups result, the
// closest groups are merged until the limit holds. It sets Hit.Cluster.
func ClusterHits(hits []Hit, threshold float64, maxClusters int) []Cluster {
	if len(hits) == 0 {
		return nil
	}
	// Over-segment with leader clustering seeded by the loudest hits, so
	// the reference for each group is a clean, strong example...
	order := make([]int, len(hits))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return hits[order[a]].Level > hits[order[b]].Level })
	var cents [][]float64
	for _, i := range order {
		best, bd := -1, math.Inf(1)
		for c, cent := range cents {
			if d := dist(hits[i].Feature, cent); d < bd {
				best, bd = c, d
			}
		}
		if best < 0 || bd > threshold/2 {
			cents = append(cents, append([]float64(nil), hits[i].Feature...))
		}
	}
	var assign []int
	for iter := 0; iter < 6; iter++ {
		cents, assign = kmeansStep(hits, cents)
	}
	// ...then merge groups whose centres are closer than threshold, and
	// keep merging (closest first, small groups preferred) while there are
	// more groups than sample slots.
	for len(cents) > 1 {
		counts := make([]int, len(cents))
		for _, a := range assign {
			counts[a]++
		}
		ba, bb, bd, braw := -1, -1, math.Inf(1), 0.0
		for a := range cents {
			for b := a + 1; b < len(cents); b++ {
				raw := dist(cents[a], cents[b])
				d := raw
				if raw >= threshold { // only merging for the slot limit
					d = threshold + raw*math.Sqrt(float64(min(counts[a], counts[b])))
				}
				if d < bd {
					ba, bb, bd, braw = a, b, d, raw
				}
			}
		}
		if braw >= threshold && len(cents) <= maxClusters {
			break
		}
		for i, a := range assign {
			switch {
			case a == bb:
				assign[i] = ba
			case a > bb:
				assign[i] = a - 1
			}
		}
		cents = append(cents[:bb], cents[bb+1:]...)
		cents = centroids(hits, assign, cents)
	}
	if len(cents) == 0 {
		return nil
	}
	cents, assign = kmeansStep(hits, cents)

	clusters := make([]Cluster, len(cents))
	for i := range clusters {
		clusters[i].Centroid = cents[i]
		clusters[i].Rep = -1
	}
	for i, a := range assign {
		hits[i].Cluster = a
		clusters[a].Hits = append(clusters[a].Hits, i)
	}
	for ci := range clusters {
		clusters[ci].Rep = pickRep(hits, &clusters[ci])
	}
	// Drop clusters that ended up empty.
	out := clusters[:0]
	remap := make([]int, len(clusters))
	for ci, c := range clusters {
		if len(c.Hits) == 0 {
			remap[ci] = -1
			continue
		}
		remap[ci] = len(out)
		out = append(out, c)
	}
	for i := range hits {
		hits[i].Cluster = remap[hits[i].Cluster]
	}
	return out
}

func kmeansStep(hits []Hit, cents [][]float64) ([][]float64, []int) {
	assign := make([]int, len(hits))
	for i, h := range hits {
		best, bd := 0, math.Inf(1)
		for c, cent := range cents {
			if d := dist(h.Feature, cent); d < bd {
				best, bd = c, d
			}
		}
		assign[i] = best
	}
	return centroids(hits, assign, cents), assign
}

// centroids returns the per-dimension mean feature of each group, ignoring
// unknown (NaN) values; a dimension nobody knows keeps its old value.
func centroids(hits []Hit, assign []int, cents [][]float64) [][]float64 {
	dim := len(hits[0].Feature)
	next := make([][]float64, len(cents))
	counts := make([][]int, len(cents))
	for c := range next {
		next[c] = make([]float64, dim)
		counts[c] = make([]int, dim)
	}
	for i, a := range assign {
		for k, v := range hits[i].Feature {
			if !math.IsNaN(v) {
				next[a][k] += v
				counts[a][k]++
			}
		}
	}
	for c := range next {
		for k := range next[c] {
			if counts[c][k] == 0 {
				next[c][k] = cents[c][k] // keeps NaN for unknown dims
			} else {
				next[c][k] /= float64(counts[c][k])
			}
		}
	}
	return next
}

// pickRep chooses the hit that will become the sample: close to the
// centroid, loud, and with a long uncut tail.
func pickRep(hits []Hit, c *Cluster) int {
	if len(c.Hits) == 0 {
		return -1
	}
	best, bs := c.Hits[0], math.Inf(-1)
	maxLen, maxLevel := 0, 0.0
	for _, i := range c.Hits {
		maxLen = max(maxLen, hits[i].End-hits[i].Start)
		maxLevel = math.Max(maxLevel, hits[i].Level)
	}
	for _, i := range c.Hits {
		h := hits[i]
		score := -dist(h.Feature, c.Centroid) +
			3*float64(h.End-h.Start)/float64(maxLen) +
			2*h.Level/maxLevel
		if score > bs {
			best, bs = i, score
		}
	}
	return best
}
