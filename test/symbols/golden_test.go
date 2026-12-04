package symbols_test

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/scoutbin/syntax/lang"
)

var update = flag.Bool("update", false, "rewrite the expected outlines")

const fixtureDir = "../testdata/lang"

func TestFixtureOutlines(t *testing.T) {
	dirs, err := os.ReadDir(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	eng := newEngine(t)
	for _, dir := range dirs {
		l, ok := lang.ByID(dir.Name())
		if !ok {
			t.Fatalf("fixture directory %s is not a built-in language", dir.Name())
		}
		t.Run(l.ID, func(t *testing.T) {
			samples, err := filepath.Glob(filepath.Join(fixtureDir, l.ID, "sample.*"))
			if err != nil || len(samples) != 1 {
				t.Fatalf("want one sample for %s, got %v (%v)", l.ID, samples, err)
			}
			src, err := os.ReadFile(samples[0])
			if err != nil {
				t.Fatal(err)
			}
			got := render(extract(t, eng, l, src))
			golden := filepath.Join(fixtureDir, l.ID, "outline.txt")
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("outline differs from %s (run with -update to rewrite it):\n--- got\n%s\n--- want\n%s", golden, got, want)
			}
		})
	}
}
