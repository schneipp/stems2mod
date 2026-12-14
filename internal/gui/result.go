package gui

import (
	"fmt"
	"strings"

	"stems2mod/internal/app"
	"stems2mod/internal/mod"
)

type resultJSON struct {
	Title       string       `json:"title"`
	BPM         float64      `json:"bpm"`
	Estimated   bool         `json:"estimated"`
	FirstBeat   float64      `json:"firstBeat"`
	Speed       int          `json:"speed"`
	Tempo       int          `json:"tempo"`
	SampleBytes int          `json:"sampleBytes"`
	Budget      int          `json:"budgetNeeded"`
	BudgetOK    bool         `json:"budgetOK"`
	Events      int          `json:"events"`
	Dropped     int          `json:"dropped"`
	Positions   int          `json:"positions"`
	Unique      int          `json:"uniquePatterns"`
	Seconds     float64      `json:"seconds"`
	Stems       []stemJSON   `json:"stems"`
	Samples     []sampleJSON `json:"samples"`
	Warnings    []string     `json:"warnings"`
	Order       []int        `json:"order"`
	Patterns    [][]string   `json:"patterns"` // per pattern: 64 rows of text
	Summary     string       `json:"summary"`
}

type stemJSON struct {
	Name    string `json:"name"`
	Mode    string `json:"mode"`
	Events  int    `json:"events"`
	Samples int    `json:"samples"`
	Unique  int    `json:"unique"`
	Dropped int    `json:"dropped"`
}

type sampleJSON struct {
	Name   string  `json:"name"`
	Note   string  `json:"note"`
	Rate   float64 `json:"rate"`
	Bytes  int     `json:"bytes"`
	Volume int     `json:"volume"`
}

func toJSON(r *app.Result) *resultJSON {
	m, rep, t := r.Module, r.Report, r.Timing
	out := &resultJSON{
		Title: m.Title, BPM: t.BPM, Estimated: r.Estimated, FirstBeat: r.Phase,
		Speed: t.Speed, Tempo: t.Tempo, SampleBytes: rep.SampleBytes,
		Budget: r.BudgetNeeded, BudgetOK: r.BudgetOK,
		Events: rep.Events - rep.Dropped, Dropped: rep.Dropped,
		Positions: rep.Positions, Unique: rep.UniquePatterns,
		Seconds:  float64(rep.Rows) * t.PlaybackRowSeconds(),
		Warnings: append([]string{}, r.Warnings...),
		Order:    m.Order,
		Summary:  app.Summary(r),
	}
	for _, s := range r.Result.Stems {
		out.Stems = append(out.Stems, stemJSON{s.Name, s.Mode.String(), s.Events, s.Samples, s.Unique, s.Dropped})
	}
	for _, s := range r.Samples {
		out.Samples = append(out.Samples, sampleJSON{s.Name, mod.NoteName(s.Note), s.Rate, s.Bytes, s.Volume})
	}
	for _, p := range m.Patterns {
		out.Patterns = append(out.Patterns, patternText(p))
	}
	return out
}

// patternText renders rows the way trackers show them:
// "C-3 01 C20 | --- .. ... | ...".
func patternText(p *mod.Pattern) []string {
	rows := make([]string, mod.Rows)
	for r := range p {
		cells := make([]string, mod.Channels)
		for c, cell := range p[r] {
			note := "---"
			if cell.Note >= 0 {
				note = mod.NoteName(cell.Note)
			}
			smp := ".."
			if cell.Sample > 0 {
				smp = fmt.Sprintf("%02d", cell.Sample)
			}
			fx := "..."
			if cell.Effect != 0 || cell.Param != 0 {
				fx = fmt.Sprintf("%X%02X", cell.Effect, cell.Param)
			}
			cells[c] = note + " " + smp + " " + fx
		}
		rows[r] = strings.Join(cells, " | ")
	}
	return rows
}
