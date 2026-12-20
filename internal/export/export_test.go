package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shotindex/internal/model"
	"shotindex/internal/timecode"
)

func sampleIndex() *model.Index {
	created := time.Date(2026, 6, 13, 15, 30, 0, 0, time.FixedZone("CDT", -5*3600))
	a := &model.Clip{
		ID: "aaaaaaaaaa", Name: "A001C001_260613AB", SourceFile: "A001C001_260613AB.MXF", Path: "/v/FX6/A001C001_260613AB.MXF",
		Camera: "FX6", Rate: timecode.Rate{Num: 24000, Den: 1001}, FPS: "23.976", TCBase: 24,
		StartTC: "15:30:00:00", EndTC: "15:32:05:09", Duration: 125.5, Frames: 3009, AudioChannels: 4,
		Created: created, Day: "2026-06-13", EventID: "D1-E01", Gamma: "s-cinetone",
		AudioQC: []model.ChannelQC{{Channel: 4, Notes: []string{"60 Hz hum: De-hum"}}},
		Segments: []*model.Segment{
			{Index: 1, Start: 0, End: 38, StartTC: "15:30:00:00", EndTC: "15:30:37:23", Category: "processional", Kind: "music", Beat: "processional",
				Scale: "wide", People: "group", Setting: "outdoor", Audio: "music", Motion: "static", Light: "normal",
				Description: "Bride walks down the aisle\twith her father — guests standing", Keywords: []string{"aisle", "bride"}},
			{Index: 2, Start: 38, End: 125.5, StartTC: "15:30:37:23", EndTC: "15:32:05:09", Category: "ceremony", Kind: "speech", Beat: "ceremony",
				Audio: "speech", Motion: "static", Light: "normal"},
		},
	}
	b := &model.Clip{
		ID: "bbbbbbbbbb", Name: "C0002", SourceFile: "C0002.MP4", Path: "/v/A7RV/C0002.MP4",
		Camera: "A7R V", Rate: timecode.Rate{Num: 60000, Den: 1001}, FPS: "59.94", TCBase: 30, Drop: true,
		StartTC: "15:31:00;02", EndTC: "15:31:50;01", Duration: 50, Frames: 2997, AudioChannels: 2,
		Created: created.Add(time.Minute), Day: "2026-06-13", EventID: "D1-E01",
		Segments: []*model.Segment{{Index: 1, Start: 0, End: 50, StartTC: "15:31:00;02", EndTC: "15:31:50;01", Category: "music", Kind: "music", Audio: "music"}},
	}
	// Same file name as another camera's clip: the marker files must not collide.
	c := &model.Clip{
		ID: "cccccccccc", Name: "C0002", SourceFile: "C0002.MP4", Path: "/v/A7RVb/C0002.MP4",
		Camera: "A7R V", Rate: timecode.Rate{Num: 24000, Den: 1001}, FPS: "23.976", TCBase: 24,
		StartTC: "16:00:00:00", EndTC: "16:00:10:00", Duration: 10, Frames: 240, AudioChannels: 2,
		Created: created.Add(30 * time.Minute), Day: "2026-06-13", EventID: "D1-E02",
		Segments: []*model.Segment{{Index: 1, Start: 0, End: 10, StartTC: "16:00:00:00", EndTC: "16:00:10:00", Category: "b-roll", Kind: "b-roll", Audio: "ambient"}},
	}
	return &model.Index{
		Clips: []*model.Clip{a, b, c},
		Events: []*model.Event{
			{ID: "D1-E01", Day: "2026-06-13", Label: "D1-E01 15:30–15:32"},
			{ID: "D1-E02", Day: "2026-06-13", Label: "D1-E02 16:00–16:00"},
		},
	}
}

func TestALE(t *testing.T) {
	dir := t.TempDir()
	files, err := WriteALEs(dir, sampleIndex(), Options{AvidFormat: "1080", IDColumn: "Source File", IDValue: "file"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 {
		t.Fatalf("expected clips and subclips files for two frame rates, got %v", files)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "subclips_23.976fps.ale"))
	lines := strings.Split(string(data), "\n")
	want := []string{"Heading", "FIELD_DELIM\tTABS", "VIDEO_FORMAT\t1080", "AUDIO_FORMAT\t48khz", "FPS\t23.976", "", "Column"}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: %q, want %q", i, lines[i], w)
		}
	}
	header := strings.Split(lines[7], "\t")
	if strings.Join(header[:5], ",") != "Name,Tracks,Start,End,Source File" {
		t.Errorf("header: %v", header[:5])
	}
	if lines[8] != "" || lines[9] != "Data" {
		t.Errorf("section layout: %q %q", lines[8], lines[9])
	}
	rows := lines[10:]
	if rows[len(rows)-1] != "" {
		t.Error("file must end with a newline")
	}
	rows = rows[:len(rows)-1]
	if len(rows) != 3 {
		t.Fatalf("expected 3 subclip rows at 23.976, got %d", len(rows))
	}
	for _, r := range rows {
		f := strings.Split(r, "\t")
		if len(f) != len(header) {
			t.Errorf("row has %d fields, header %d: %q", len(f), len(header), r)
		}
	}
	first := strings.Split(rows[0], "\t")
	if first[0] != "A001C001_260613AB.01 processional" || first[1] != "VA1A2A3A4" || first[2] != "15:30:00:00" || first[3] != "15:30:37:23" || first[4] != "A001C001_260613AB.MXF" {
		t.Errorf("first row: %v", first[:5])
	}
	// The tab and the dash inside the description must not survive.
	if got := first[len(first)-1]; got != "Bride walks down the aisle with her father - guests standing" {
		t.Errorf("comment: %q", got)
	}
	for _, r := range string(data) {
		if r > 127 {
			t.Fatalf("non-ASCII character %q in ALE", r)
		}
	}

	// Tape matching with the bare clip name, and Windows line endings.
	dir2 := t.TempDir()
	if _, err := WriteALEs(dir2, sampleIndex(), Options{AvidFormat: "CUSTOM", IDColumn: "Tape", IDValue: "stem", CRLF: true}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(dir2, "clips_59.94fps.ale"))
	s := string(data)
	if !strings.Contains(s, "VIDEO_FORMAT\tCUSTOM\r\n") || !strings.Contains(s, "FPS\t59.94\r\n") || !strings.Contains(s, "\tEnd\tTape\t") {
		t.Errorf("heading: %q", s[:120])
	}
	if !strings.Contains(s, "C0002\tVA1A2\t15:31:00;02\t15:31:50;01\tC0002\t") {
		t.Errorf("drop-frame row missing: %q", s)
	}
}

func TestMarkers(t *testing.T) {
	dir := t.TempDir()
	n, err := WriteMarkers(dir, sampleIndex(), Options{})
	if err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "2026-06-13", "FX6", "A001C001_260613AB.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("markers: %q", lines)
	}
	f := strings.Split(lines[0], "\t")
	if len(f) != 8 || f[0] != "shotindex" || f[1] != "15:30:00:00" || f[2] != "V1" || f[3] != "green" || f[5] != "1" || f[6] != "" || f[7] != "green" {
		t.Errorf("marker fields: %q", f)
	}
	if !strings.HasPrefix(f[4], "processional | music | wide | group | outdoor | sound: music | static | Bride walks") {
		t.Errorf("marker comment: %q", f[4])
	}
	// Two clips called C0002 on the same camera and day get separate files.
	matches, _ := filepath.Glob(filepath.Join(dir, "2026-06-13", "A7R V", "C0002*.txt"))
	if len(matches) != 2 {
		t.Errorf("expected two marker files for the two C0002 clips, got %v", matches)
	}
}

func TestCSVAndHTML(t *testing.T) {
	dir := t.TempDir()
	idx := sampleIndex()
	if err := WriteCSV(filepath.Join(dir, "clips.csv"), filepath.Join(dir, "shots.csv"), idx); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "shots.csv"))
	if got := strings.Count(string(data), "\n"); got != 5 {
		t.Errorf("shots.csv has %d lines, want header + 4", got)
	}
	if err := WriteHTML(filepath.Join(dir, "index.html"), idx, Options{AvidFormat: "1080", IDColumn: "Source File", IDValue: "file"}); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	if strings.Contains(string(page), "__DATA__") || !strings.Contains(string(page), `"A001C001_260613AB"`) {
		t.Error("index data was not embedded in the page")
	}
	if err := WriteJSON(filepath.Join(dir, "index.json"), idx); err != nil {
		t.Fatal(err)
	}
	back, err := ReadJSON(filepath.Join(dir, "index.json"))
	if err != nil || len(back.Clips) != 3 || back.Clips[1].Segments[0].StartTC != "15:31:00;02" {
		t.Errorf("round trip: %v", err)
	}
}
