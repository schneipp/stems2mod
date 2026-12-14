# stems2mod

Wandelt Spuren (Stems) aus Ableton Live oder ein fertiges MP3 in ein
4-Kanal-ProTracker-MOD für den echten Amiga (Ziel: A1200) um.

- **Drum-Spuren** werden in Einzelschläge zerlegt. Ähnliche Schläge teilen
  sich ein Sample, die Lautstärke kommt über `Cxx`.
- **Tonale Spuren** (Bass, Vocals, Flächen) werden in Beat-Stücke
  geschnitten. Jedes Stück, das schon einmal vorkam, wird nicht neu
  gespeichert, sondern aus dem vorhandenen Sample per `9xx` (Sample-Offset)
  abgespielt.
- **MP3** wird vorher mit Demucs (KI) in Drums, Bass, Vocals und Rest
  getrennt.
- Tempo und erster Beat werden automatisch erkannt, wenn kein BPM angegeben
  ist.

## Oberfläche

```sh
go build -o stems2mod-gui ./cmd/stems2mod-gui
./stems2mod-gui
```

Startet einen kleinen Server nur auf diesem Rechner (127.0.0.1) und öffnet
den Browser. Dort Dateien hineinziehen, Einstellungen wählen, umwandeln,
Original und Amiga-Vorschau vergleichen, Patterns ansehen und das MOD
herunterladen.

## Kommandozeile

```sh
go build -o stems2mod ./cmd/stems2mod
./stems2mod -bpm 124 -o song.mod -preview song.wav kick.wav snare.wav hats.wav bass.wav
./stems2mod -o song.mod -preview song.wav song.mp3      # trennt per Demucs
```

- Stems in Ableton **ab Takt 1** und mit gleicher Länge exportieren
  (WAV 16/24 Bit oder 32 Bit float, beliebige Samplerate).
- Reihenfolge der Dateien = Wichtigkeit. Wenn mehr als vier Klänge
  gleichzeitig spielen, weichen die hinteren Spuren zuerst.
- Der Modus wird am Dateinamen geraten (kick, snare, hat, drum, perc ...
  = Drums, alles andere = tonal). Erzwingen mit `datei.wav:hits` oder
  `datei.wav:chunks`.
- `-preview` rendert das Ergebnis mit dem eingebauten Player.
- `-dump-samples DIR` schreibt die gewählten Samples als WAV zum Anhören.

### MP3-Trennung einrichten

Demucs läuft als externes Programm:

```sh
python3 -m pip install demucs
```

Beim ersten Lauf lädt Demucs sein Modell herunter. `htdemucs` ist schnell,
`htdemucs_ft` besser, aber etwa viermal langsamer, `htdemucs_6s` trennt
zusätzlich Gitarre und Piano.

Wichtige Optionen (`./stems2mod -h` zeigt alle):

| Option | Standard | Bedeutung |
|---|---|---|
| `-bpm` | erkennen | Song-Tempo |
| `-first-beat` | 0 | Zeit des ersten Beats in Sekunden (nur mit `-bpm`) |
| `-rpb` | 4 | Zeilen pro Beat (4 = 16tel, ein Pattern = 4 Takte) |
| `-note` | C-3 | Abspielnote der Samples, bestimmt die Samplerate (C-3 = 16,6 kHz, A-3 = 27,9 kHz) |
| `-budget` | 1048576 | Sample-Speicher in Bytes (A1200: 2 MB Chip-RAM insgesamt) |
| `-min-note` | C-2 | so weit darf der Budget-Optimierer die Samplerate senken |
| `-similarity` | 6 | dB-Abstand, unter dem Drum-Schläge ein Sample teilen |
| `-chunk-beats` | 1 | Länge der Stücke tonaler Spuren in Beats |
| `-chunk-similarity` | 0,92 | Korrelation, ab der zwei Stücke als Wiederholung gelten |
| `-demucs-model` | htdemucs | Demucs-Modell für MP3 |

### Grenzen

- Tonale Spuren brauchen viel Speicher, wenn sich wenig wiederholt (z. B.
  Vocals). Der Optimierer senkt dann die Samplerate. Bei Songs mit vielen
  Kopien im Arrangement klappt es am besten.
- Springt die Wiedergabe mitten in ein gespeichertes Stück, liegt der
  Einsprung auf 256 Bytes genau (das ist die Auflösung von `9xx`), also
  bis zu ±8 ms daneben bei 16,6 kHz.
- Aus einem MP3 kommt das Schlagzeug als ein Bus. Einzelne Drum-Stems aus
  Ableton geben deutlich bessere Ergebnisse.

## Wie es funktioniert

### Drums

1. **Onsets:** Spectral Flux mit adaptivem Schwellwert, danach Feinjustierung
   auf den Anfang des Anschlags im Waveform. Flux-Spitzen in einem
   abklingenden Klang (Pitch-Sweep einer Kick) werden verworfen, weil die
   Energie dort nicht steigt.
2. **Fingerprint pro Schlag:** Log-Bandenergien der ersten ~30 ms
   (lautstärkeunabhängig) plus Abklingkurve bis 250 ms. Damit werden offene
   und geschlossene Hi-Hats unterschieden.
3. **Clustering:** Leader-Clustering, k-Means und Zusammenführen bis zum
   Schwellwert bzw. bis die 31 Sample-Slots reichen. Der Repräsentant eines
   Clusters ist ein lauter Schlag mit möglichst langem, unverdecktem
   Ausklang.
4. **Samples:** Ausklang unter -45 dB abschneiden, auf die Rate der
   Abspielnote resamplen (Windowed Sinc), auf Vollaussteuerung normalisieren,
   TPDF-Dither auf 8 Bit. Passt nicht alles ins Budget, wird das größte
   Sample halbtonweise tiefer gelegt.
5. **Lautstärke:** Jeder Schlag bekommt seine Lautstärke über `Cxx`.
   Ähnliche Lautstärken werden zu Velocity-Stufen zusammengefasst. Die
   häufigste Stufe wird Standardlautstärke des Samples und braucht kein
   Kommando.
6. **Timing:** MOD-Tempo = Song-BPM bei Speed 6 und 4 Zeilen pro Beat.
   Schläge, die deutlich neben dem Raster liegen (Swing), bekommen eine
   `EDx`-Verzögerung in Ticks, sofern der Effekt-Slot frei ist.
7. **Kanäle:** Zeile für Zeile, wichtigste Spur zuerst. Eine Spur bleibt
   wenn möglich auf ihrem Kanal. Sonst wird ein freier Kanal genommen, sonst
   der Klang der unwichtigsten Spur abgeschnitten.
8. **Patterns:** identische 64-Zeilen-Patterns werden in der Orderliste
   wiederverwendet. Am Songende kürzt `D00` das letzte Pattern.

### Tonale Spuren

1. Die Spur wird ab dem ersten Beat in Stücke von `-chunk-beats` Beats
   geschnitten. Stille Stücke werden zu einem Notenstopp (`C00`).
2. Jedes Stück wird mit allen bisher gespeicherten verglichen
   (normierte Korrelation bei 4 kHz, Pegel innerhalb 1,5 dB). Treffer
   spielen das gespeicherte Stück ab.
3. Neue Stücke, die direkt aufeinander folgen, werden als zusammenhängende
   Strecke gespeichert. So spielt eine neue Phrase mit einer einzigen Note
   durch, ohne Knackser an den Stückgrenzen.
4. Mehrere Strecken teilen sich ein Sample. Jede beginnt auf einer
   256-Byte-Grenze in den ersten 64 KB, damit `9xx` sie erreicht.

### Tempo

Jeder Onset wird für ein Kandidaten-Tempo zu einem Zeiger auf dem
16tel-Raster. Die Länge der Zeigersumme misst, wie gut die Schläge auf dem
Raster liegen, ihr Winkel gibt die Phase. Der Beat ist die 16tel-Position
mit dem meisten Gewicht. Langsame Songs werden manchmal mit doppeltem Tempo
erkannt, was für die Umwandlung keinen Unterschied macht.

## Entwicklung

```sh
go test ./...
go run ./cmd/gentest -o testdata   # synthetische Drum-Stems mit bekannten Schlägen
```

## Ideen für später

- Tonale Spuren als Noten: Tonhöhe pro Note (oder MIDI-Import), ein Sample
  pro Instrument, Tonhöhe über die Amiga-Periode. Spart sehr viel Speicher.
- Vormischen: Klänge, die immer zusammen auftreten, in ein Sample mischen,
  um Kanäle zu sparen.
