// Package gui serves the browser-based user interface: a local web server
// that takes stems or an MP3, runs the conversion and offers the module,
// a preview render and a pattern view.
package gui

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"stems2mod/internal/app"
	"stems2mod/internal/audio"
	"stems2mod/internal/convert"
	"stems2mod/internal/mod"
	"stems2mod/internal/separate"
	"stems2mod/internal/wav"
)

//go:embed web
var webFS embed.FS

// Server holds the running jobs. Work files live under Dir.
type Server struct {
	Dir  string
	mu   sync.Mutex
	jobs map[string]*job
}

type job struct {
	mu     sync.Mutex
	dir    string
	log    []string
	done   bool
	err    string
	result *resultJSON
	wake   chan struct{} // closed and replaced on every update
	files  []string
}

func (j *job) add(line string) {
	j.mu.Lock()
	j.log = append(j.log, line)
	close(j.wake)
	j.wake = make(chan struct{})
	j.mu.Unlock()
}

func (j *job) finish(res *resultJSON, err error) {
	j.mu.Lock()
	j.done = true
	j.result = res
	if err != nil {
		j.err = err.Error()
	}
	close(j.wake)
	j.wake = make(chan struct{})
	j.mu.Unlock()
}

// New returns a server keeping work files in dir.
func New(dir string) *Server { return &Server{Dir: dir, jobs: map[string]*job{}} }

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/jobs", s.create)
	mux.HandleFunc("GET /api/jobs/{id}/events", s.events)
	mux.HandleFunc("GET /api/jobs/{id}/{file}", s.file)
	return mux
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	d := &separate.Demucs{}
	st := map[string]any{"demucs": d.Check() == nil}
	if err := d.Check(); err != nil {
		st["demucsError"] = err.Error()
	}
	cfg := convert.DefaultConfig()
	st["defaults"] = map[string]any{
		"note": mod.NoteName(cfg.Note), "minNote": mod.NoteName(cfg.MinNote), "budget": cfg.Budget,
		"rowsPerBeat": cfg.RowsPerBeat, "chunkBeats": cfg.ChunkBeats, "similarity": cfg.Similarity,
	}
	writeJSON(w, st)
}

// settings is what the form sends besides the files.
type settings struct {
	BPM         float64  `json:"bpm"`
	FirstBeat   float64  `json:"firstBeat"`
	Note        string   `json:"note"`
	MinNote     string   `json:"minNote"`
	Budget      int      `json:"budget"`
	RowsPerBeat int      `json:"rowsPerBeat"`
	ChunkBeats  float64  `json:"chunkBeats"`
	Similarity  float64  `json:"similarity"`
	Title       string   `json:"title"`
	Model       string   `json:"model"`
	Separate    bool     `json:"separate"`
	Modes       []string `json:"modes"` // per file: hits, chunks
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var st settings
	if err := json.Unmarshal([]byte(r.FormValue("settings")), &st); err != nil {
		http.Error(w, "settings: "+err.Error(), http.StatusBadRequest)
		return
	}
	id := newID()
	dir := filepath.Join(s.Dir, id)
	if err := os.MkdirAll(filepath.Join(dir, "in"), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	headers := r.MultipartForm.File["files"]
	if len(headers) == 0 {
		http.Error(w, "no files", http.StatusBadRequest)
		return
	}
	var files []string
	for i, fh := range headers {
		// One folder per file keeps the original name (it names the
		// samples) and the order.
		sub := filepath.Join(dir, "in", fmt.Sprintf("%02d", i+1))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		p := filepath.Join(sub, sanitize(fh.Filename))
		if err := saveUpload(fh, p); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		arg := p
		if i < len(st.Modes) && st.Modes[i] != "" && st.Modes[i] != "auto" {
			arg += ":" + st.Modes[i]
		}
		files = append(files, arg)
	}

	cfg := convert.DefaultConfig()
	cfg.BPM, cfg.Phase = st.BPM, st.FirstBeat
	if st.Budget > 0 {
		cfg.Budget = st.Budget
	}
	if st.RowsPerBeat > 0 {
		cfg.RowsPerBeat = st.RowsPerBeat
	}
	if st.ChunkBeats > 0 {
		cfg.ChunkBeats = st.ChunkBeats
	}
	if st.Similarity > 0 {
		cfg.Similarity = st.Similarity
	}
	for _, n := range []struct {
		in  string
		out *int
	}{{st.Note, &cfg.Note}, {st.MinNote, &cfg.MinNote}} {
		if n.in == "" {
			continue
		}
		v, err := mod.ParseNote(n.in)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		*n.out = v
	}
	cfg.Title = st.Title
	if cfg.Title == "" {
		cfg.Title = strings.TrimSuffix(headers[0].Filename, filepath.Ext(headers[0].Filename))
	}
	if len(cfg.Title) > 20 {
		cfg.Title = cfg.Title[:20]
	}

	j := &job{dir: dir, wake: make(chan struct{}), files: files}
	s.mu.Lock()
	s.jobs[id] = j
	s.mu.Unlock()

	appJob := app.Job{
		Files:       files,
		Output:      filepath.Join(dir, "song.mod"),
		Config:      cfg,
		Separate:    st.Separate,
		DemucsModel: st.Model,
		StemsDir:    filepath.Join(dir, "stems"),
		Preview:     filepath.Join(dir, "preview.wav"),
	}
	go func() {
		res, err := app.Run(context.Background(), appJob, j.add)
		if err != nil {
			j.finish(nil, err)
			return
		}
		j.add("Mixing the original for comparison")
		src := res.Stems
		if res.Mix != "" {
			src = []string{res.Mix}
		}
		if err := writeOriginal(src, filepath.Join(dir, "original.wav")); err != nil {
			j.add("original: " + err.Error())
		}
		j.finish(toJSON(res), nil)
	}()
	writeJSON(w, map[string]string{"id": id})
}

// events streams log lines and the final result as server-sent events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	j := s.job(r.PathValue("id"))
	if j == nil {
		http.NotFound(w, r)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	sent := 0
	for {
		j.mu.Lock()
		lines := j.log[sent:]
		done, errMsg, res, wake := j.done, j.err, j.result, j.wake
		j.mu.Unlock()
		for _, l := range lines {
			b, _ := json.Marshal(l)
			fmt.Fprintf(w, "event: log\ndata: %s\n\n", b)
		}
		sent += len(lines)
		if done {
			if errMsg != "" {
				b, _ := json.Marshal(errMsg)
				fmt.Fprintf(w, "event: failed\ndata: %s\n\n", b)
			} else {
				b, _ := json.Marshal(res)
				fmt.Fprintf(w, "event: done\ndata: %s\n\n", b)
			}
			fl.Flush()
			return
		}
		fl.Flush()
		select {
		case <-wake:
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	j := s.job(r.PathValue("id"))
	if j == nil {
		http.NotFound(w, r)
		return
	}
	name := map[string]string{"song.mod": "song.mod", "preview.wav": "preview.wav", "original.wav": "original.wav"}[r.PathValue("file")]
	if name == "" {
		http.NotFound(w, r)
		return
	}
	if name == "song.mod" {
		title := "song"
		j.mu.Lock()
		if j.result != nil && j.result.Title != "" {
			title = sanitize(j.result.Title)
		}
		j.mu.Unlock()
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", title+".mod"))
	}
	http.ServeFile(w, r, filepath.Join(j.dir, name))
}

func (s *Server) job(id string) *job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id]
}

// writeOriginal mixes the converted stems for an A/B comparison.
func writeOriginal(paths []string, out string) error {
	var mix []float64
	rate := 0
	for _, p := range paths {
		a, err := audio.Load(app.ParseStem(p).Path)
		if err != nil {
			return err
		}
		if rate == 0 {
			rate = a.Rate
		}
		if a.Rate != rate {
			continue // mismatched rates; the comparison is only a guide
		}
		if len(a.Samples) > len(mix) {
			mix = append(mix, make([]float64, len(a.Samples)-len(mix))...)
		}
		for i, v := range a.Samples {
			mix[i] += v
		}
	}
	peak := 0.0
	for _, v := range mix {
		peak = max(peak, v, -v)
	}
	if peak > 0.98 {
		for i := range mix {
			mix[i] *= 0.98 / peak
		}
	}
	return wav.WriteFile(out, &wav.Audio{Rate: rate, Samples: mix})
}

func saveUpload(fh *multipart.FileHeader, path string) error {
	f, err := fh.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, f); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func sanitize(name string) string {
	name = filepath.Base(name)
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
