package analyze

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"shotindex/internal/ffx"
)

// TestCalibrate prints per-file feature summaries for the audio files in
// $SHOTINDEX_AUDIO_DIR. It is a tuning aid and is skipped otherwise.
func TestCalibrate(t *testing.T) {
	dir := os.Getenv("SHOTINDEX_AUDIO_DIR")
	if dir == "" {
		t.Skip("SHOTINDEX_AUDIO_DIR not set")
	}
	tools, err := ffx.Locate("", "")
	if err != nil {
		t.Skip(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.wav"))
	sort.Strings(files)
	for _, f := range files {
		a, err := AnalyzeAudio(context.Background(), tools, f, 1, 1)
		if err != nil || a == nil {
			t.Fatalf("%s: %v", f, err)
		}
		counts := map[string]int{}
		var m Second
		n := float32(len(a.Seconds))
		for _, s := range a.Seconds {
			counts[s.Class]++
			m.DB += s.DB / n
			m.Flat += s.Flat / n
			m.Mod += s.Mod / n
			m.Depth += s.Depth / n
			m.LowE += s.LowE / n
			m.Beat += s.Beat / n
			m.Bass += s.Bass / n
			m.Cent += s.Cent / n
		}
		fmt.Printf("%-22s db %6.1f flat %.2f mod %.2f depth %.2f lowE %.2f beat %.2f bass %.2f cent %5.0f  %v  qc %+v\n",
			filepath.Base(f), m.DB, m.Flat, m.Mod, m.Depth, m.LowE, m.Beat, m.Bass, m.Cent, counts, a.QC[0].Notes)
	}
}
