package analysis

import (
	"math"

	"stems2mod/internal/dsp"
)

// Chunk is one grid-aligned slice of a stem (for example one beat).
type Chunk struct {
	Start, End int // sample range in the stem
	Silent     bool
	ID         int // index of the first chunk that sounds the same; -1 if silent
}

// ChunkOptions tunes chunking.
type ChunkOptions struct {
	// Similarity is the minimum normalised correlation (0..1) for two
	// chunks to count as the same audio.
	Similarity float64
	// LevelTolerance is the largest level difference in dB between two
	// chunks that count as the same.
	LevelTolerance float64
	// SilenceDB marks chunks quieter than this (relative to the stem's
	// loudest chunk) as silent.
	SilenceDB float64
}

// DefaultChunkOptions finds repeats that are copies in the arrangement
// (copy-pasted clips, loops) and ignores near misses.
var DefaultChunkOptions = ChunkOptions{Similarity: 0.92, LevelTolerance: 1.5, SilenceDB: -45}

// SplitChunks cuts x into chunks of chunkSec seconds starting at phase
// seconds (the first chunk may start before 0 and is then shortened), and
// gives chunks that repeat earlier audio the ID of their first occurrence.
func SplitChunks(x []float64, rate int, phase, chunkSec float64, opt ChunkOptions) []Chunk {
	var chunks []Chunk
	var clipped []bool // chunk starts before the audio and is shortened
	for k := 0; ; k++ {
		a := int(math.Round((phase + float64(k)*chunkSec) * float64(rate)))
		b := int(math.Round((phase + float64(k+1)*chunkSec) * float64(rate)))
		if a >= len(x) {
			break
		}
		if b <= 0 {
			continue
		}
		chunks = append(chunks, Chunk{Start: max(0, a), End: min(len(x), b)})
		clipped = append(clipped, a < 0)
	}

	// Compare at a reduced rate: enough to tell audio apart, much faster.
	const cmpRate = 4000
	low := dsp.Resample(x, float64(rate), cmpRate)
	scale := float64(cmpRate) / float64(rate)
	seg := func(c Chunk) []float64 {
		a := int(float64(c.Start) * scale)
		b := min(len(low), int(float64(c.End)*scale))
		return low[min(a, b):b]
	}
	rms := make([]float64, len(chunks))
	loud := 0.0
	for i, c := range chunks {
		rms[i] = dsp.RMS(seg(c))
		loud = math.Max(loud, rms[i])
	}
	silence := loud * math.Pow(10, opt.SilenceDB/20)
	tol := math.Pow(10, opt.LevelTolerance/20)

	var uniques []int
	for i := range chunks {
		c := &chunks[i]
		if rms[i] <= silence {
			c.Silent, c.ID = true, -1
			continue
		}
		c.ID = i
		si := seg(*c)
		for _, u := range uniques {
			ratio := rms[i] / rms[u]
			if ratio > tol || ratio < 1/tol {
				continue
			}
			su := seg(chunks[u])
			// The first chunk can be a little short when the grid starts
			// just before the audio; allow 2 %, comparing the ends then.
			n := min(len(su), len(si))
			if max(len(su), len(si))-n > max(2, n/50) {
				continue
			}
			a, b := si[:n], su[:n]
			if clipped[i] || clipped[u] {
				a, b = si[len(si)-n:], su[len(su)-n:]
			}
			if correlation(a, b) >= opt.Similarity {
				c.ID = u
				break
			}
		}
		if c.ID == i {
			uniques = append(uniques, i)
		}
	}
	return chunks
}

func correlation(a, b []float64) float64 {
	var ab, aa, bb float64
	for i := range a {
		ab += a[i] * b[i]
		aa += a[i] * a[i]
		bb += b[i] * b[i]
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

// Run is a stretch of consecutive chunks that are all first occurrences.
// Its audio is stored once, contiguously, so playing it back needs a
// single note.
type Run struct {
	Chunks []int // chunk indices, consecutive in time
}

// Runs groups the unique chunks into runs. A run ends at a silent chunk,
// at a repeat, or after maxChunks chunks.
func Runs(chunks []Chunk, maxChunks int) []Run {
	var runs []Run
	var cur []int
	flush := func() {
		if len(cur) > 0 {
			runs = append(runs, Run{Chunks: cur})
			cur = nil
		}
	}
	for i, c := range chunks {
		if c.Silent || c.ID != i {
			flush()
			continue
		}
		cur = append(cur, i)
		if len(cur) >= maxChunks {
			flush()
		}
	}
	flush()
	return runs
}
