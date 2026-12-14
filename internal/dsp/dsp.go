// Package dsp holds the small signal-processing toolkit the analysis needs:
// FFT, short-time spectra, resampling and level helpers.
package dsp

import (
	"math"
	"math/cmplx"
)

// FFT computes an in-place radix-2 FFT. len(x) must be a power of two.
func FFT(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a, b := x[start+k], x[start+k+size/2]*wk
				x[start+k], x[start+k+size/2] = a+b, a-b
				wk *= w
			}
		}
	}
}

// Hann returns a Hann window of length n.
func Hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

// STFT holds magnitude spectra of consecutive frames.
type STFT struct {
	Size, Hop, Rate int
	Mag             [][]float64 // [frame][bin], bins 0..Size/2
}

// FrameTime returns the centre time in seconds of frame i.
func (s *STFT) FrameTime(i int) float64 {
	return (float64(i*s.Hop) + float64(s.Size)/2) / float64(s.Rate)
}

// ComputeSTFT computes magnitude spectra of x with a Hann window.
func ComputeSTFT(x []float64, rate, size, hop int) *STFT {
	win := Hann(size)
	s := &STFT{Size: size, Hop: hop, Rate: rate}
	buf := make([]complex128, size)
	for start := 0; start+size <= len(x) || start == 0; start += hop {
		for i := 0; i < size; i++ {
			v := 0.0
			if start+i < len(x) {
				v = x[start+i] * win[i]
			}
			buf[i] = complex(v, 0)
		}
		FFT(buf)
		mag := make([]float64, size/2+1)
		for i := range mag {
			mag[i] = cmplx.Abs(buf[i])
		}
		s.Mag = append(s.Mag, mag)
		if start+size > len(x) {
			break
		}
	}
	return s
}

// Resample converts x from inRate to outRate with a windowed-sinc filter
// that also low-passes below the lower Nyquist frequency.
func Resample(x []float64, inRate, outRate float64) []float64 {
	if inRate == outRate {
		return append([]float64(nil), x...)
	}
	ratio := inRate / outRate
	n := int(math.Floor(float64(len(x)) / ratio))
	out := make([]float64, n)
	fc := math.Min(1, outRate/inRate) * 0.95
	const half = 16 // zero crossings on each side
	width := float64(half) / fc
	for i := range out {
		t := float64(i) * ratio
		lo := int(math.Ceil(t - width))
		hi := int(math.Floor(t + width))
		var sum, norm float64
		for k := lo; k <= hi; k++ {
			d := t - float64(k)
			h := fc * sinc(fc*d) * blackman(d/width)
			norm += h
			if k >= 0 && k < len(x) {
				sum += x[k] * h
			}
		}
		if norm != 0 {
			out[i] = sum / norm
		}
	}
	return out
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

// blackman evaluates a Blackman window on [-1, 1].
func blackman(x float64) float64 {
	if x <= -1 || x >= 1 {
		return 0
	}
	p := math.Pi * (x + 1)
	return 0.42 - 0.5*math.Cos(p) + 0.08*math.Cos(2*p)
}

// Peak returns the maximum absolute value of x.
func Peak(x []float64) float64 {
	m := 0.0
	for _, v := range x {
		if a := math.Abs(v); a > m {
			m = a
		}
	}
	return m
}

// RMS returns the root mean square of x.
func RMS(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	var s float64
	for _, v := range x {
		s += v * v
	}
	return math.Sqrt(s / float64(len(x)))
}

// DB converts an amplitude ratio to decibels.
func DB(a float64) float64 { return 20 * math.Log10(math.Max(a, 1e-12)) }
