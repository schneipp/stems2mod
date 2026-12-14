package convert

import (
	"testing"

	"stems2mod/internal/synth"
	"stems2mod/internal/wav"
)

func TestChunkStemReusesRepeats(t *testing.T) {
	const bpm, bars = 120, 8
	bass := synth.Bass(bpm, bars)
	drums := synth.Drums(bpm, bars, 0, 1)
	inputs := []Input{
		{Name: "kick", Audio: &wav.Audio{Rate: synth.Rate, Samples: drums[0].Samples}, Mode: Hits},
		{Name: "bass", Audio: &wav.Audio{Rate: synth.Rate, Samples: bass.Samples}, Mode: Chunks},
	}
	cfg := DefaultConfig()
	cfg.BPM = bpm
	res, err := Convert(inputs, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := res.Stems[1]
	t.Logf("bass: %d sounding chunks, %d stored, %d slots; module %d bytes samples, %d patterns for %d positions",
		b.Events, b.Unique, b.Samples, res.Report.SampleBytes, res.Report.UniquePatterns, res.Report.Positions)
	// The normal bar has 3 different beats (beats 1 and 3 are the same),
	// the fill bar 4; everything else repeats.
	if b.Unique != 7 {
		t.Errorf("%d unique chunks, want 7", b.Unique)
	}
	if res.Report.Dropped != 0 {
		t.Errorf("%d events dropped", res.Report.Dropped)
	}
	// Bars 1-4 and 5-8 are the same music: apart from the tempo commands
	// in the first row, their patterns must match.
	m := res.Module
	p0, p1 := *m.Patterns[m.Order[0]], *m.Patterns[m.Order[1]]
	for c := range p0[0] {
		if p0[0][c].Effect == 0xF {
			p0[0][c].Effect, p0[0][c].Param = 0, 0
		}
	}
	if p0 != p1 {
		t.Error("the second four bars are not written like the first four")
	}
}

func TestEstimatedTempoFromStems(t *testing.T) {
	drums := synth.Drums(128, 8, 0.002, 5)
	var inputs []Input
	for _, s := range drums[:3] {
		inputs = append(inputs, Input{Name: s.Name, Audio: &wav.Audio{Rate: synth.Rate, Samples: s.Samples}, Mode: Hits})
	}
	res, err := Convert(inputs, DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Estimated || res.Timing.BPM != 128 {
		t.Errorf("tempo %.3f (estimated %v), want 128", res.Timing.BPM, res.Estimated)
	}
}
