package segment

import (
	"testing"

	"shotindex/internal/analyze"
	"shotindex/internal/model"
	"shotindex/internal/timecode"
)

func secs(spec ...any) []analyze.Second {
	var out []analyze.Second
	for i := 0; i < len(spec); i += 2 {
		for k := 0; k < spec[i+1].(int); k++ {
			out = append(out, analyze.Second{Class: spec[i].(string), DB: -20})
		}
	}
	return out
}

func frames(dur float64, hist func(t float64) byte) []analyze.Frame {
	var out []analyze.Frame
	for t := 0.0; t < dur; t += 0.5 {
		h := make([]byte, 64)
		h[hist(t)] = 255
		f := analyze.Frame{T: t, Luma: 0.4, Hi: 0.8, Hist: h, Diff: 1, Resid: 1}
		if int(t*2)%10 == 0 {
			f.Kept = "f.jpg"
		}
		out = append(out, f)
	}
	return out
}

func clip(dur float64) *model.Clip {
	r := timecode.Rate{Num: 24000, Den: 1001}
	c := &model.Clip{Name: "X", Rate: r, FPS: "23.976", TCBase: 24, StartTC: "01:00:00:00", Duration: dur, AudioStreams: 1, AudioChannels: 2}
	c.Frames = int64(dur * r.Float())
	c.EndTC = c.Clock().EndExclusive(c.Frames).String()
	return c
}

func TestSmooth(t *testing.T) {
	s := secs("music", 20, "speech", 1, "music", 3, "speech", 30, "crowd", 2, "speech", 10)
	tl := Smooth(s, 4)
	runs := []string{}
	for i, c := range tl.Class {
		if i == 0 || c != tl.Class[i-1] {
			runs = append(runs, c)
		}
	}
	if len(runs) != 2 || runs[0] != "music" || runs[1] != "speech" {
		t.Errorf("runs: %v", runs)
	}
}

func TestBuildAudioBoundariesAndTimecode(t *testing.T) {
	c := clip(120)
	r := &analyze.Result{
		Video: &analyze.Video{Frames: frames(120, func(float64) byte { return 3 })},
		Audio: &analyze.Audio{Seconds: secs("music", 40, "speech", 50, "music", 30)},
	}
	segs := Build(c, r, Options{MinLen: 8, MaxLen: 180}, nil)
	if len(segs) != 3 {
		t.Fatalf("got %d segments", len(segs))
	}
	want := []string{"music", "speech", "music"}
	for i, s := range segs {
		if s.Kind != want[i] || s.Audio != want[i] {
			t.Errorf("segment %d: kind %s audio %s", i, s.Kind, s.Audio)
		}
		if i > 0 && s.StartTC != segs[i-1].EndTC {
			t.Errorf("segment %d starts at %s but the previous ends at %s", i, s.StartTC, segs[i-1].EndTC)
		}
		if s.Thumb == "" {
			t.Errorf("segment %d has no thumbnail", i)
		}
	}
	if segs[0].StartTC != "01:00:00:00" || segs[2].EndTC != c.EndTC {
		t.Errorf("ends: %s .. %s (clip ends %s)", segs[0].StartTC, segs[2].EndTC, c.EndTC)
	}
	// 40 s at 23.976 is frame 959 = 39 s 23 frames of timecode.
	if segs[1].StartTC != "01:00:39:23" {
		t.Errorf("second segment starts at %s", segs[1].StartTC)
	}
}

func TestBuildSceneChangeAndLimits(t *testing.T) {
	c := clip(600)
	// The picture changes completely at 200 s; the sound never changes.
	r := &analyze.Result{
		Video: &analyze.Video{Frames: frames(600, func(t float64) byte {
			if t < 200 {
				return 1
			}
			return 40
		})},
		Audio: &analyze.Audio{Seconds: secs("ambient", 600)},
	}
	segs := Build(c, r, Options{MinLen: 8, MaxLen: 0}, nil)
	if len(segs) != 2 || segs[1].Start < 199 || segs[1].Start > 202 {
		t.Fatalf("scene change not found: %+v", segs)
	}
	// With a maximum length the two long stretches are divided further.
	segs = Build(c, r, Options{MinLen: 8, MaxLen: 120}, nil)
	for _, s := range segs {
		if s.End-s.Start > 150 {
			t.Errorf("segment of %.0f s exceeds the limit", s.End-s.Start)
		}
	}
	if len(segs) < 5 {
		t.Errorf("expected at least 5 segments, got %d", len(segs))
	}
	// Forced boundaries (from a vision model) are honoured exactly.
	segs = Build(c, r, Options{MinLen: 8, MaxLen: 0}, []float64{100, 103})
	found := 0
	for _, s := range segs {
		if s.Start == 100 || s.Start == 103 {
			found++
		}
	}
	if found != 2 {
		t.Errorf("forced boundaries missing: %+v", segs)
	}
}

func TestKinds(t *testing.T) {
	c := clip(10)
	c.SlowMotion = true
	r := &analyze.Result{Video: &analyze.Video{Frames: frames(10, func(float64) byte { return 1 })}}
	c.AudioStreams = 0
	segs := Build(c, r, Options{}, nil)
	if len(segs) != 1 || segs[0].Kind != "slow-motion" || segs[0].Audio != "none" {
		t.Errorf("slow motion: %+v", segs[0])
	}
	c = clip(10)
	dark := frames(10, func(float64) byte { return 0 })
	for i := range dark {
		dark[i].Luma, dark[i].Hi = 0.01, 0.02
	}
	segs = Build(c, &analyze.Result{Video: &analyze.Video{Frames: dark}, Audio: &analyze.Audio{Seconds: secs("silent", 10)}}, Options{}, nil)
	if segs[0].Kind != "non-content" || segs[0].Light != "dark" {
		t.Errorf("lens cap: %+v", segs[0])
	}
}
