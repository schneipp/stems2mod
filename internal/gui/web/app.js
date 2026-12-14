"use strict";
// stems2mod web UI. Everything talks to the local server only.

const $ = (id) => document.getElementById(id);
let files = []; // {file, mode}

const NOTES = [];
const NAMES = ["C-", "C#", "D-", "D#", "E-", "F-", "F#", "G-", "G#", "A-", "A#", "B-"];
const PERIODS = [856, 808, 762, 720, 678, 640, 604, 570, 538, 508, 480, 453,
  428, 404, 381, 360, 339, 320, 302, 285, 269, 254, 240, 226,
  214, 202, 190, 180, 170, 160, 151, 143, 135, 127, 120, 113];
for (let i = 0; i < 36; i++) {
  NOTES.push({ name: NAMES[i % 12] + (Math.floor(i / 12) + 1), hz: 3546895 / PERIODS[i] });
}

function fillNotes(select, value) {
  for (const n of NOTES) {
    const o = document.createElement("option");
    o.value = n.name;
    o.textContent = `${n.name}  (${(n.hz / 1000).toFixed(1)} kHz)`;
    select.append(o);
  }
  select.value = value;
}

async function init() {
  const st = await (await fetch("api/status")).json();
  const d = st.defaults;
  fillNotes($("note"), d.note);
  fillNotes($("minNote"), d.minNote);
  $("budget").value = Math.round(d.budget / 1024);
  $("rpb").value = String(d.rowsPerBeat);
  $("chunkBeats").value = String(d.chunkBeats);
  $("similarity").value = d.similarity;
  $("demucs").textContent = st.demucs
    ? "Demucs ist installiert: ein einzelnes MP3 wird automatisch in Stems getrennt."
    : "Demucs nicht gefunden. Für MP3-Trennung: Python 3 installieren und „pip install demucs“ ausführen. WAV-Stems funktionieren auch ohne.";
}

function isMix() {
  return files.length === 1 && /\.mp3$/i.test(files[0].file.name) && files[0].mode === "auto";
}

// Same rule as the converter: names that sound like percussion are drums.
const DRUM_NAME = /kick|snare|hat|drum|perc|clap|tom|cymbal|ride|crash|shaker|rim|bd|sd|hh/i;

function renderFiles() {
  const ol = $("files");
  ol.innerHTML = "";
  files.forEach((f, i) => {
    const li = document.createElement("li");
    li.innerHTML = `<span class="num">${i + 1}</span><span class="name"></span>
      <select title="Wie die Spur umgewandelt wird">
        <option value="auto">automatisch</option>
        <option value="hits">Drums (Einzelschläge)</option>
        <option value="chunks">Tonal (Beat-Stücke)</option>
      </select>
      <span class="actions"><button title="nach oben">↑</button><button title="nach unten">↓</button><button title="entfernen">✕</button></span>`;
    li.querySelector(".name").textContent = f.file.name;
    const sel = li.querySelector("select");
    const guess = isMix() ? "Mix, wird getrennt" : DRUM_NAME.test(f.file.name) ? "Drums" : "Tonal";
    sel.options[0].textContent = `automatisch (${guess})`;
    sel.value = f.mode;
    sel.onchange = () => { f.mode = sel.value; renderFiles(); };
    const [up, down, del] = li.querySelectorAll("button");
    up.onclick = () => { if (i > 0) { [files[i - 1], files[i]] = [files[i], files[i - 1]]; renderFiles(); } };
    down.onclick = () => { if (i < files.length - 1) { [files[i + 1], files[i]] = [files[i], files[i + 1]]; renderFiles(); } };
    del.onclick = () => { files.splice(i, 1); renderFiles(); };
    ol.append(li);
  });
  $("go").disabled = files.length === 0;
  $("go").textContent = isMix() ? "Trennen und umwandeln" : "Umwandeln";
}

function addFiles(list) {
  for (const f of list) {
    if (/\.(wav|wave|mp3)$/i.test(f.name)) files.push({ file: f, mode: "auto" });
  }
  renderFiles();
}

const drop = $("drop");
drop.addEventListener("dragover", (e) => { e.preventDefault(); drop.classList.add("over"); });
drop.addEventListener("dragleave", () => drop.classList.remove("over"));
drop.addEventListener("drop", (e) => { e.preventDefault(); drop.classList.remove("over"); addFiles(e.dataTransfer.files); });
drop.addEventListener("click", (e) => { if (e.target === drop || e.target.tagName === "P") $("pick").click(); });
$("pick").addEventListener("change", (e) => { addFiles(e.target.files); e.target.value = ""; });

$("go").onclick = async () => {
  const settings = {
    bpm: parseFloat($("bpm").value) || 0,
    firstBeat: parseFloat($("firstBeat").value) || 0,
    note: $("note").value,
    minNote: $("minNote").value,
    budget: (parseInt($("budget").value, 10) || 0) * 1024,
    rowsPerBeat: parseInt($("rpb").value, 10),
    chunkBeats: parseFloat($("chunkBeats").value),
    similarity: parseFloat($("similarity").value) || 0,
    model: $("model").value,
    title: $("title").value,
    modes: files.map((f) => f.mode),
  };
  const form = new FormData();
  for (const f of files) form.append("files", f.file);
  form.append("settings", JSON.stringify(settings));

  $("go").disabled = true;
  $("progress").hidden = false;
  $("result").hidden = true;
  $("log").textContent = "Dateien werden übertragen …\n";
  const r = await fetch("api/jobs", { method: "POST", body: form });
  if (!r.ok) { fail(await r.text()); return; }
  const { id } = await r.json();
  const es = new EventSource(`api/jobs/${id}/events`);
  let lastProgress = false;
  es.addEventListener("log", (e) => {
    const line = JSON.parse(e.data);
    const log = $("log");
    const isProgress = /\d+%\|/.test(line); // Demucs progress bar
    if (isProgress && lastProgress) {
      log.textContent = log.textContent.replace(/[^\n]*\n$/, line + "\n");
    } else {
      log.textContent += line + "\n";
    }
    lastProgress = isProgress;
    log.scrollTop = log.scrollHeight;
  });
  es.addEventListener("failed", (e) => { es.close(); fail(JSON.parse(e.data)); });
  es.addEventListener("done", (e) => { es.close(); show(id, JSON.parse(e.data)); $("go").disabled = false; });
};

function fail(msg) {
  $("log").textContent += "\nFehler: " + msg + "\n";
  $("go").disabled = false;
}

function tile(v, k) {
  return `<div class="tile"><div class="v">${v}</div><div class="k">${k}</div></div>`;
}

function esc(s) {
  return String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
}

const COLORS = ["#1f4f9c", "#f08a24", "#2e8b57", "#8e44ad", "#c0392b", "#16a085", "#7f8c8d", "#d35400"];

function show(id, r) {
  $("result").hidden = false;
  const kb = (b) => (b / 1024).toFixed(0) + " KB";
  $("tiles").innerHTML =
    tile(r.bpm.toFixed(2), r.estimated ? "BPM (erkannt)" : "BPM") +
    tile(`${r.speed}/${r.tempo}`, "Speed / Tempo") +
    tile(r.samples.length + " / 31", "Samples") +
    tile(kb(r.sampleBytes), "Sample-Speicher") +
    tile(`${r.uniquePatterns} / ${r.positions}`, "Patterns / Positionen") +
    tile(r.events, "Noten") +
    tile(r.dropped, "verworfen (Kanäle voll)") +
    tile(formatTime(r.seconds), "Länge");
  $("warnings").innerHTML = (r.warnings || []).map((w) => `<div class="warning">${esc(w)}</div>`).join("");

  const t = Date.now();
  $("orig").src = `api/jobs/${id}/original.wav?t=${t}`;
  $("prev").src = `api/jobs/${id}/preview.wav?t=${t}`;
  $("download").href = `api/jobs/${id}/song.mod`;

  // Memory bar: each sample's share of the budget.
  const budget = Math.max(r.sampleBytes, parseInt($("budget").value, 10) * 1024 || r.sampleBytes);
  $("memory").innerHTML = r.samples.map((s, i) =>
    `<div style="width:${(100 * s.bytes / budget).toFixed(2)}%;background:${COLORS[i % COLORS.length]}" title="${esc(s.name)}: ${kb(s.bytes)}"></div>`).join("");

  $("stems").innerHTML = "<tr><th>#</th><th>Spur</th><th>Modus</th><th>Ereignisse</th><th>gespeichert</th><th>Samples</th><th>verworfen</th></tr>" +
    r.stems.map((s, i) => `<tr><td class="num">${i + 1}</td><td>${esc(s.name)}</td><td>${s.mode === "hits" ? "Drums" : "Tonal"}</td>
      <td class="num">${s.events}</td><td class="num">${s.mode === "hits" ? "–" : s.unique + " Stücke"}</td>
      <td class="num">${s.samples}</td><td class="num">${s.dropped}</td></tr>`).join("");
  $("samples").innerHTML = "<tr><th>#</th><th>Name</th><th>Note</th><th>Rate</th><th>Bytes</th><th>Vol</th></tr>" +
    r.samples.map((s, i) => `<tr><td class="num">${String(i + 1).padStart(2, "0")}</td><td>${esc(s.name)}</td><td>${s.note}</td>
      <td class="num">${(s.rate / 1000).toFixed(1)} kHz</td><td class="num">${s.bytes}</td><td class="num">${s.volume}</td></tr>`).join("");

  const order = $("order");
  order.innerHTML = "";
  r.order.forEach((p, pos) => {
    const b = document.createElement("button");
    b.textContent = `${String(pos).padStart(2, "0")}:${String(p).padStart(2, "0")}`;
    b.title = `Position ${pos}, Pattern ${p}`;
    b.onclick = () => { order.querySelectorAll("button").forEach((x) => x.classList.remove("on")); b.classList.add("on"); showPattern(r, p); };
    order.append(b);
    if (pos === 0) b.classList.add("on");
  });
  showPattern(r, r.order[0]);
  $("result").scrollIntoView({ behavior: "smooth" });
}

function showPattern(r, p) {
  const rpb = parseInt($("rpb").value, 10) || 4;
  $("pattern").innerHTML = r.patterns[p].map((row, i) =>
    `<span class="row-num">${String(i).padStart(2, "0")}</span>  <span class="${i % rpb === 0 ? "beat" : ""}">${esc(row)}</span>`).join("\n");
}

function formatTime(s) {
  const m = Math.floor(s / 60);
  return `${m}:${String(Math.round(s - 60 * m)).padStart(2, "0")}`;
}

init();
