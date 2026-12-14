package arrange

import (
	"math"
	"testing"
)

func TestTiming(t *testing.T) {
	cases := []struct {
		bpm          float64
		rpb          int
		speed, tempo int
	}{
		{120, 4, 6, 120},
		{174, 4, 6, 174},
		{300, 4, 5, 250}, // tempo 300 does not exist, use fewer ticks per row
		{70, 8, 6, 140},
	}
	for _, c := range cases {
		tm, err := NewTiming(c.bpm, c.rpb)
		if err != nil {
			t.Fatal(err)
		}
		if tm.Speed != c.speed || tm.Tempo != c.tempo {
			t.Errorf("%v BPM: speed %d tempo %d, want %d/%d", c.bpm, tm.Speed, tm.Tempo, c.speed, c.tempo)
		}
		if d := math.Abs(tm.PlaybackRowSeconds()/tm.RowSeconds() - 1); d > 0.01 {
			t.Errorf("%v BPM: row length off by %.2f%%", c.bpm, 100*d)
		}
	}
}

func TestVelocityLayers(t *testing.T) {
	ev := []Event{{Amp: 1.0}, {Amp: 0.9}, {Amp: 0.95}, {Amp: 0.4}, {Amp: 0.42}}
	f := velocityLevels(ev, 1, 1, 2.5)[0]
	if f(1.0) != f(0.9) {
		t.Error("1.0 and 0.9 are within 2.5 dB and should share a layer")
	}
	if f(0.4) == f(0.9) {
		t.Error("0.4 and 0.9 should be separate layers")
	}
}

func TestBuildDedupsAndAllocates(t *testing.T) {
	src := []*SampleSource{
		{Name: "kick", Audio: make([]float64, 4410), Rate: 44100, Note: 24},
		{Name: "hat", Audio: make([]float64, 441), Rate: 44100, Note: 24},
	}
	data := [][]int8{make([]int8, 1658), make([]int8, 166)}
	tm, _ := NewTiming(120, 4)
	var ev []Event
	for step := 0; step < 128; step++ { // 2 patterns of the same 1-bar groove
		ts := float64(step) * tm.RowSeconds()
		if step%4 == 0 {
			ev = append(ev, Event{Stem: 0, Sample: 0, Time: ts, Amp: 1})
		}
		ev = append(ev, Event{Stem: 1, Sample: 1, Time: ts, Amp: 0.5})
	}
	m, rep, err := Build(src, data, ev, Options{Timing: tm, VelocityTolerance: 2.5})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Dropped != 0 {
		t.Errorf("%d events dropped", rep.Dropped)
	}
	if len(m.Order) != 2 {
		t.Errorf("%d positions, want 2", len(m.Order))
	}
	// Pattern 0 carries the speed/tempo commands, so it differs from 1;
	// a third identical pattern would reuse pattern 1.
	if len(m.Patterns) != 2 {
		t.Errorf("%d patterns, want 2", len(m.Patterns))
	}
	if m.Samples[1].Volume != 32 {
		t.Errorf("hat default volume %d, want 32", m.Samples[1].Volume)
	}
	if c := m.Patterns[1][0][0]; c.Sample != 1 || c.Note != 24 {
		t.Errorf("kick not on channel 1: %+v", c)
	}
	if err := m.WriteFile(t.TempDir() + "/x.mod"); err != nil {
		t.Fatal(err)
	}
	if r := m.Patterns[0][0]; r[2].Effect != 0xF || r[2].Param != 6 || r[3].Effect != 0xF || r[3].Param != 120 {
		t.Errorf("speed/tempo should use the free channels 3 and 4: %+v", r)
	}
}
