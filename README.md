# stems2mod

Wandelt Spuren (Stems), die aus Ableton Live exportiert wurden, in ein
4-Kanal-ProTracker-MOD für den echten Amiga (Ziel: A1200) um.

Stand: **Meilenstein 1, Drums.** Jede Spur wird als Folge von One-Shots
behandelt. Tonale Spuren (Bass, Lead) und Flächen folgen in den nächsten
Meilensteinen.

## Benutzung

```sh
go build -o stems2mod ./cmd/stems2mod
./stems2mod -bpm 124 -o song.mod -preview song-preview.wav kick.wav snare.wav hats.wav
```

- Alle Stems in Ableton **ab Takt 1** und mit gleicher Länge exportieren
  (WAV, 16/24 Bit oder 32 Bit float, beliebige Samplerate).
- Reihenfolge der Dateien = Wichtigkeit. Wenn mehr als vier Klänge
  gleichzeitig spielen, weichen die hinteren Spuren zuerst.
- Pro Drum ein eigener Stem liefert deutlich bessere Ergebnisse als ein
  zusammengemischter Drum-Bus.
- `-preview` rendert das Ergebnis mit `openmpt123` (falls installiert) zum
  Vergleich mit dem Original. Hinweis: openmpt rundet die Tick-Länge, die
  Vorschau läuft dadurch minimal schneller (ca. 1 ms pro Sekunde bei 120 BPM).
  Der echte Amiga läuft genauer.
- `-dump-samples DIR` schreibt die gewählten Samples als WAV zum Anhören.

Wichtige Optionen (`./stems2mod -h` zeigt alle):

| Option | Standard | Bedeutung |
|---|---|---|
| `-bpm` | – | Song-Tempo aus Ableton (Pflicht) |
| `-rpb` | 4 | Zeilen pro Beat (4 = 16tel, ein Pattern = 4 Takte) |
| `-note` | C-3 | Abspielnote der Samples, bestimmt die Samplerate (C-3 = 16,6 kHz, A-3 = 27,9 kHz) |
| `-budget` | 1000000 | Sample-Speicher in Bytes (A1200: 2 MB Chip-RAM insgesamt) |
| `-min-note` | C-2 | so weit darf der Budget-Optimierer die Samplerate senken |
| `-similarity` | 6 | dB-Abstand, unter dem Schläge dasselbe Sample teilen. Höher = weniger Samples |
| `-velocity-tolerance` | 2,5 | dB-Bereich, der zu einer Velocity-Stufe zusammengefasst wird. Hilft bei der Wiederverwendung von Patterns |

## Wie es funktioniert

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
   wiederverwendet.

## Entwicklung

```sh
go test ./...
go run ./cmd/gentest -o testdata   # synthetische Drum-Stems mit bekannten Schlägen
```

## Nächste Meilensteine

- Tonale Spuren: Tonhöhe pro Note (oder MIDI-Import), ein Sample pro
  Instrument, Tonhöhe über die Amiga-Periode, Loop-Punkte.
- Flächen und Vocals: Takt-Stücke schneiden und wiederholte Stücke zu einem
  Sample zusammenfassen.
- Vormischen: Klänge, die immer zusammen auftreten, in ein Sample mischen,
  um Kanäle zu sparen.
