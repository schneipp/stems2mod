package separate

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A stand-in for Demucs that writes empty stem files where the real one
// would, so the wiring can be tested without PyTorch.
const fakeDemucs = `#!/bin/sh
while [ $# -gt 1 ]; do
  case "$1" in
    -n) model=$2; shift 2;;
    -o) out=$2; shift 2;;
    --filename) shift 2;;
    *) shift;;
  esac
done
mkdir -p "$out/$model"
for s in drums bass other vocals; do : > "$out/$model/$s.wav"; done
echo "100%|##########| 10/10" >&2
`

func TestDemucsWiring(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "demucs")
	if err := os.WriteFile(script, []byte(fakeDemucs), 0o755); err != nil {
		t.Fatal(err)
	}
	d := &Demucs{Command: []string{script}}
	var lines []string
	stems, err := d.Separate(context.Background(), "song.mp3", filepath.Join(dir, "out"), func(s string) { lines = append(lines, s) })
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range stems {
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "drums,bass,vocals,other" {
		t.Errorf("stem order %s", got)
	}
	if len(lines) == 0 || !strings.Contains(lines[len(lines)-1], "100%") {
		t.Errorf("progress lines %q", lines)
	}
}
