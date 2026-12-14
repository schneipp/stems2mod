package wav

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// build makes a stereo WAV with the given format tag, bit depth and frames
// (left, right) encoded by enc.
func build(tag, bits int, extensible bool, frames [][2]float64, enc func(float64) []byte) []byte {
	var data bytes.Buffer
	for _, f := range frames {
		data.Write(enc(f[0]))
		data.Write(enc(f[1]))
	}
	var fmtc bytes.Buffer
	w := func(v any) { binary.Write(&fmtc, binary.LittleEndian, v) }
	outerTag := tag
	if extensible {
		outerTag = fmtExtensible
	}
	w(uint16(outerTag))
	w(uint16(2))
	w(uint32(48000))
	w(uint32(48000 * 2 * bits / 8))
	w(uint16(2 * bits / 8))
	w(uint16(bits))
	if extensible {
		w(uint16(22))
		w(uint16(bits))
		w(uint32(3))
		w(uint16(tag))
		fmtc.Write(make([]byte, 14))
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	binary.Write(&out, binary.LittleEndian, uint32(4+8+fmtc.Len()+8+data.Len()+8+2))
	out.WriteString("WAVE")
	out.WriteString("LIST") // an unrelated chunk Ableton-style exports may carry
	binary.Write(&out, binary.LittleEndian, uint32(2))
	out.Write([]byte{0, 0})
	out.WriteString("fmt ")
	binary.Write(&out, binary.LittleEndian, uint32(fmtc.Len()))
	out.Write(fmtc.Bytes())
	out.WriteString("data")
	binary.Write(&out, binary.LittleEndian, uint32(data.Len()))
	out.Write(data.Bytes())
	return out.Bytes()
}

func TestReadFormats(t *testing.T) {
	frames := [][2]float64{{0.5, 0.5}, {-0.25, 0.25}, {1, -1}}
	want := []float64{0.5, 0, 0}
	cases := map[string][]byte{
		"pcm24 extensible": build(fmtPCM, 24, true, frames, func(v float64) []byte {
			i := int32(math.Round(v * 8388607))
			return []byte{byte(i), byte(i >> 8), byte(i >> 16)}
		}),
		"float32": build(fmtFloat, 32, false, frames, func(v float64) []byte {
			b := make([]byte, 4)
			binary.LittleEndian.PutUint32(b, math.Float32bits(float32(v)))
			return b
		}),
		"pcm16": build(fmtPCM, 16, false, frames, func(v float64) []byte {
			b := make([]byte, 2)
			binary.LittleEndian.PutUint16(b, uint16(int16(math.Round(v*32767))))
			return b
		}),
	}
	for name, b := range cases {
		a, err := Read(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if a.Rate != 48000 || len(a.Samples) != len(want) {
			t.Fatalf("%s: rate %d, %d samples", name, a.Rate, len(a.Samples))
		}
		for i, v := range want {
			if math.Abs(a.Samples[i]-v) > 1e-3 {
				t.Errorf("%s: sample %d = %f, want %f", name, i, a.Samples[i], v)
			}
		}
	}
}
