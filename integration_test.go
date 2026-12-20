package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shotindex/internal/analyze"
	"shotindex/internal/export"
	"shotindex/internal/ffx"
	"shotindex/internal/segment"
)

// The end-to-end tests make tiny clips with ffmpeg's built-in sources and
// encoders, so they need nothing but ffmpeg itself. They are skipped when it
// is not installed.

const sidecarTmpl = `<?xml version="1.0" encoding="UTF-8"?>
<NonRealTimeMeta xmlns="urn:schemas-professionalDisc:nonRealTimeMeta:ver.2.20">
	<LtcChangeTable tcFps="%d" halfStep="false"><LtcChange frameCount="0" value="%s" status="increment"/></LtcChangeTable>
	<CreationDate value="%s"/>
	<VideoFormat><VideoFrame videoCodec="AVC" captureFps="%s" formatFps="%s"/></VideoFormat>
	<Device manufacturer="Sony" modelName="%s" serialNo="%s"/>
</NonRealTimeMeta>`

func makeCards(t *testing.T, tools *ffx.Tools) string {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(tools.FFmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	// Alpha-style card: ten seconds, five silent then five of loud noise,
	// with a change of picture at the same moment.
	clipDir := filepath.Join(root, "A7RV", "PRIVATE", "M4ROOT", "CLIP")
	os.MkdirAll(clipDir, 0o755)
	run("-f", "lavfi", "-i", "color=c=0x204060:s=320x180:r=24000/1001:d=5",
		"-f", "lavfi", "-i", "testsrc2=s=320x180:r=24000/1001:d=5",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=5",
		"-f", "lavfi", "-i", "anoisesrc=r=48000:c=white:a=0.3:d=5",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v];[3:a]aformat=channel_layouts=stereo[n];[2:a][n]concat=n=2:v=0:a=1[a]",
		"-map", "[v]", "-map", "[a]", "-c:v", "mpeg4", "-q:v", "4", "-g", "12", "-c:a", "pcm_s16le",
		"-timecode", "01:00:00:00", filepath.Join(clipDir, "C0001.MOV"))
	os.WriteFile(filepath.Join(clipDir, "C0001M01.XML"),
		[]byte(fmt.Sprintf(sidecarTmpl, 24, "00000001", "2026-06-13T14:00:00-05:00", "23.98p", "23.98p", "ILCE-7RM5", "5005678")), 0o644)
	// FX6-style card: 29.97 drop-frame starting just before a minute
	// boundary, slow motion according to its sidecar, no sound.
	fxDir := filepath.Join(root, "FX6", "XDROOT", "Clip")
	os.MkdirAll(fxDir, 0o755)
	run("-f", "lavfi", "-i", "testsrc=s=320x180:r=30000/1001:d=6", "-c:v", "mpeg4", "-q:v", "4", "-g", "15", "-an",
		"-timecode", "02:00:59;20", filepath.Join(fxDir, "A001C002_260613CD.MOV"))
	os.WriteFile(filepath.Join(fxDir, "A001C002_260613CDM01.XML"),
		[]byte(fmt.Sprintf(sidecarTmpl, 30, "60590002", "2026-06-13T14:03:00-05:00", "119.88p", "29.97p", "ILME-FX6V", "4001234")), 0o644)
	return root
}

func testConfig(root, out string) *scanConfig {
	return &scanConfig{
		roots: []string{root}, out: out, jobs: 2, useProxies: true, audioSource: "auto",
		ana:      analyze.Options{Step: 0.5, KeepEvery: 1, Faces: true},
		seg:      segment.Options{MinLen: 2, MaxLen: 180},
		eventGap: 10 * time.Minute,
		exp:      export.Options{AvidFormat: "1080", IDColumn: "Source File", IDValue: "file"},
	}
}

func TestScanEndToEnd(t *testing.T) {
	tools, err := ffx.Locate("", "")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := makeCards(t, tools)
	out := filepath.Join(t.TempDir(), "out")
	cfg := testConfig(root, out)
	if err := runScan(context.Background(), tools, cfg); err != nil {
		t.Fatal(err)
	}
	idx, err := export.ReadJSON(filepath.Join(out, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Clips) != 2 || len(idx.Events) != 1 {
		t.Fatalf("clips %d events %d", len(idx.Clips), len(idx.Events))
	}
	a, fx := idx.Clips[0], idx.Clips[1]
	if a.Camera != "A7R V" || a.StartTC != "01:00:00:00" || a.EndTC != "01:00:10:00" || a.TCSource != "embedded" || a.Frames != 240 {
		t.Errorf("alpha clip: %s %s-%s %s frames %d", a.Camera, a.StartTC, a.EndTC, a.TCSource, a.Frames)
	}
	if a.Created.Format(time.RFC3339) != "2026-06-13T14:00:00-05:00" || a.Day != "2026-06-13" {
		t.Errorf("alpha created: %v", a.Created)
	}
	if len(a.Warnings) != 0 || a.Error != "" {
		t.Errorf("alpha warnings: %v %s", a.Warnings, a.Error)
	}
	if len(a.Segments) != 2 {
		t.Fatalf("alpha clip should split where sound and picture change; got %d segments", len(a.Segments))
	}
	s1, s2 := a.Segments[0], a.Segments[1]
	if s1.Audio != "silent" || s1.Kind != "b-roll" || s2.Audio == "silent" || s2.Start < 4.4 || s2.Start > 5.6 {
		t.Errorf("segments: %+v / %+v", s1, s2)
	}
	if s1.EndTC != s2.StartTC || s2.EndTC != a.EndTC {
		t.Errorf("timecode continuity: %s|%s .. %s (clip %s)", s1.EndTC, s2.StartTC, s2.EndTC, a.EndTC)
	}
	for _, s := range a.Segments {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(s.Thumb))); err != nil {
			t.Errorf("thumbnail missing: %v", err)
		}
	}
	// 02:00:59;20 plus 180 frames crosses a dropped minute: 02:01:05;22.
	if fx.Camera != "FX6" || !fx.Drop || fx.StartTC != "02:00:59;20" || fx.EndTC != "02:01:05;22" {
		t.Errorf("fx6 clip: %s drop=%v %s-%s", fx.Camera, fx.Drop, fx.StartTC, fx.EndTC)
	}
	if !fx.SlowMotion || len(fx.Segments) != 1 || fx.Segments[0].Kind != "slow-motion" || fx.Segments[0].Audio != "none" {
		t.Errorf("fx6 slow motion: %v %+v", fx.SlowMotion, fx.Segments)
	}
	for _, f := range []string{"index.html", "clips.csv", "shots.csv", "avid/clips_23.976fps.ale", "avid/subclips_23.976fps.ale",
		"avid/clips_29.97fps.ale", "avid/markers/2026-06-13/A7R V/C0001.txt", "avid/markers/2026-06-13/FX6/A001C002_260613CD.txt"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing output: %v", err)
		}
	}
	ale, _ := os.ReadFile(filepath.Join(out, "avid", "clips_29.97fps.ale"))
	if !strings.Contains(string(ale), "A001C002_260613CD\tV\t02:00:59;20\t02:01:05;22\tA001C002_260613CD.MOV\t") {
		t.Errorf("ALE row: %s", ale)
	}

	// A second scan must come entirely from the cache and give the same index.
	before, _ := os.ReadFile(filepath.Join(out, "cache", "analysis", a.ID+".json"))
	stat1, _ := os.Stat(filepath.Join(out, "cache", "analysis", a.ID+".json"))
	if err := runScan(context.Background(), tools, cfg); err != nil {
		t.Fatal(err)
	}
	stat2, _ := os.Stat(filepath.Join(out, "cache", "analysis", a.ID+".json"))
	after, _ := os.ReadFile(filepath.Join(out, "cache", "analysis", a.ID+".json"))
	if !stat1.ModTime().Equal(stat2.ModTime()) || string(before) != string(after) {
		t.Error("second scan re-analysed a cached clip")
	}
}

func TestScanWithVisionModel(t *testing.T) {
	tools, err := ffx.Locate("", "")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := makeCards(t, tools)
	out := filepath.Join(t.TempDir(), "out")
	// A stand-in for a local vision server. It calls the flat-colour half
	// of the first clip "details" and everything else "dancing", which it
	// can tell apart by JPEG size alone.
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"fake-vl"}]}`)
			return
		}
		calls.Add(1)
		var body struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		beat, desc := "dancing", "Guests dancing under coloured lights"
		if len(body.Messages[1].Content) < 6000 {
			beat, desc = "details", "A plain blue card"
		}
		content, _ := json.Marshal(map[string]any{"beat": beat, "scale": "wide", "people": "group", "setting": "indoor", "description": desc, "keywords": []string{"test", beat}})
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(content)}}}})
	}))
	defer srv.Close()
	cfg := testConfig(root, out)
	cfg.visionModel, cfg.visionURL, cfg.visionInterval, cfg.visionTimeout = "fake-vl", srv.URL+"/v1", 2, 10*time.Second
	if err := runScan(context.Background(), tools, cfg); err != nil {
		t.Fatal(err)
	}
	idx, _ := export.ReadJSON(filepath.Join(out, "index.json"))
	if idx.Vision != "fake-vl" {
		t.Errorf("vision model not recorded: %q", idx.Vision)
	}
	a := idx.Clips[0]
	if len(a.Segments) != 2 || a.Segments[0].Category != "details" || a.Segments[1].Category != "dancing" {
		t.Fatalf("beats: %+v", a.Segments)
	}
	s := a.Segments[1]
	if s.Kind == "" || s.Beat != "dancing" || s.Scale != "wide" || s.People != "group" || s.Setting != "indoor" || s.Description == "" || len(s.Keywords) != 2 {
		t.Errorf("labels: %+v", s)
	}
	marks, _ := os.ReadFile(filepath.Join(out, "avid", "markers", "2026-06-13", "A7R V", "C0001.txt"))
	if !strings.Contains(string(marks), "\tmagenta\tdancing | ") || !strings.Contains(string(marks), "Guests dancing under coloured lights") {
		t.Errorf("markers: %s", marks)
	}
	// Answers are cached: a second scan asks the model nothing.
	n := calls.Load()
	if n == 0 {
		t.Fatal("the vision server was never called")
	}
	if err := runScan(context.Background(), tools, cfg); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != n {
		t.Errorf("second scan asked the model %d more times", calls.Load()-n)
	}
	// A server on another machine is refused unless explicitly allowed.
	cfg.visionURL = "http://192.0.2.10:11434/v1"
	if err := runScan(context.Background(), tools, cfg); err == nil || !strings.Contains(err.Error(), "--allow-remote-vision") {
		t.Errorf("remote server was not refused: %v", err)
	}
}
