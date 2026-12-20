// Package ffx wraps the ffmpeg and ffprobe command line tools. shotindex
// uses them for all demuxing and decoding: they read every format the Sony
// bodies record (XAVC S, XAVC HS, XAVC S-I, XAVC-I and XAVC-L in MXF) and
// they are the same binaries on macOS, Windows and Linux.
package ffx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Tools holds the resolved paths of the two binaries.
type Tools struct {
	FFmpeg  string
	FFprobe string
	HWAccel string // value for -hwaccel, or "" for software decoding
}

// Locate resolves ffmpeg and ffprobe, from explicit paths or from PATH.
func Locate(ffmpeg, ffprobe string) (*Tools, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	if ffprobe == "" {
		ffprobe = "ffprobe"
	}
	fm, err := exec.LookPath(ffmpeg)
	if err != nil {
		return nil, fmt.Errorf("ffmpeg not found (%v): install FFmpeg 5.1 or newer, or pass --ffmpeg", err)
	}
	fp, err := exec.LookPath(ffprobe)
	if err != nil {
		return nil, fmt.Errorf("ffprobe not found (%v): it ships with FFmpeg, or pass --ffprobe", err)
	}
	return &Tools{FFmpeg: fm, FFprobe: fp}, nil
}

var versionRE = regexp.MustCompile(`version\s+n?(\d+)\.(\d+)`)

// Version returns ffmpeg's version banner and its major and minor numbers
// (0, 0 for git snapshot builds whose banner has no release number).
func (t *Tools) Version(ctx context.Context) (banner string, major, minor int, err error) {
	out, err := exec.CommandContext(ctx, t.FFmpeg, "-hide_banner", "-version").Output()
	if err != nil {
		return "", 0, 0, err
	}
	banner, _, _ = strings.Cut(string(out), "\n")
	if m := versionRE.FindStringSubmatch(banner); m != nil {
		major, _ = strconv.Atoi(m[1])
		minor, _ = strconv.Atoi(m[2])
	}
	return banner, major, minor, nil
}

// Stream is one stream from ffprobe.
type Stream struct {
	Index         int               `json:"index"`
	CodecName     string            `json:"codec_name"`
	CodecType     string            `json:"codec_type"`
	CodecTag      string            `json:"codec_tag_string"`
	Profile       string            `json:"profile"`
	Width         int               `json:"width"`
	Height        int               `json:"height"`
	PixFmt        string            `json:"pix_fmt"`
	RFrameRate    string            `json:"r_frame_rate"`
	AvgFrameRate  string            `json:"avg_frame_rate"`
	NbFrames      string            `json:"nb_frames"`
	Duration      string            `json:"duration"`
	StartTime     string            `json:"start_time"`
	Channels      int               `json:"channels"`
	SampleRate    string            `json:"sample_rate"`
	ColorTransfer string            `json:"color_transfer"`
	ColorPrim     string            `json:"color_primaries"`
	Tags          map[string]string `json:"tags"`
	Disposition   map[string]int    `json:"disposition"`
}

// Format is the container-level record from ffprobe.
type Format struct {
	FormatName string            `json:"format_name"`
	Duration   string            `json:"duration"`
	StartTime  string            `json:"start_time"`
	Size       string            `json:"size"`
	Tags       map[string]string `json:"tags"`
}

// ProbeResult is ffprobe's description of one file.
type ProbeResult struct {
	Streams []Stream `json:"streams"`
	Format  Format   `json:"format"`
}

// Probe runs ffprobe on a file.
func (t *Tools) Probe(ctx context.Context, path string) (*ProbeResult, error) {
	cmd := exec.CommandContext(ctx, t.FFprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %v: %s", err, firstLine(stderr.String()))
	}
	var r ProbeResult
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("ffprobe output: %w", err)
	}
	return &r, nil
}

// Tag returns a tag value, matching the key case-insensitively.
func Tag(tags map[string]string, key string) string {
	if v, ok := tags[key]; ok {
		return v
	}
	for k, v := range tags {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// TailLines keeps the last few lines of a command's stderr for error text.
func TailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}
