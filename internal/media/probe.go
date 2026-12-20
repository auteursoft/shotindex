package media

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"shotindex/internal/ffx"
	"shotindex/internal/model"
	"shotindex/internal/sony"
	"shotindex/internal/timecode"
)

// ProbeOptions controls how clip metadata is interpreted.
type ProbeOptions struct {
	// CameraMap assigns a camera label to clips whose path contains the key.
	// It is consulted only when the clip carries no Sony device record.
	CameraMap map[string]string
	// ClockOffset shifts a camera's wall clock, keyed by camera label.
	ClockOffset map[string]time.Duration
	// Zone is used to place UTC container timestamps on a local calendar day.
	Zone *time.Location
}

// Probe builds a Clip record from ffprobe output and Sony metadata.
func Probe(ctx context.Context, t *ffx.Tools, f Found, opt ProbeOptions) (*model.Clip, error) {
	st, err := os.Stat(f.Path)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(f.Path))
	base := filepath.Base(f.Path)
	c := &model.Clip{
		ID:         hex.EncodeToString(sum[:])[:10],
		Name:       strings.TrimSuffix(base, filepath.Ext(base)),
		SourceFile: base,
		Path:       f.Path,
		RelPath:    filepath.ToSlash(f.Rel),
		Root:       f.Root,
		Size:       st.Size(),
		ModTime:    st.ModTime().Unix(),
		Proxy:      f.Proxy,
	}
	pr, err := t.Probe(ctx, f.Path)
	if err != nil {
		return c, err
	}
	var video *ffx.Stream
	for i := range pr.Streams {
		s := &pr.Streams[i]
		switch s.CodecType {
		case "video":
			if video == nil && s.Disposition["attached_pic"] == 0 {
				video = s
			}
		case "audio":
			c.AudioStreams++
			c.AudioChannels += s.Channels
		}
	}
	if video == nil {
		return c, fmt.Errorf("no video stream")
	}
	c.Container = strings.Split(pr.Format.FormatName, ",")[0]
	c.VideoCodec = video.CodecName
	if video.Profile != "" {
		c.VideoCodec += " (" + video.Profile + ")"
	}
	c.Width, c.Height, c.PixFmt = video.Width, video.Height, video.PixFmt

	rate, err := timecode.ParseRate(video.RFrameRate)
	if err != nil || rate.Float() > 300 {
		rate, err = timecode.ParseRate(video.AvgFrameRate)
		if err != nil {
			return c, fmt.Errorf("no usable frame rate (%q, %q)", video.RFrameRate, video.AvgFrameRate)
		}
	}
	c.Rate = rate
	c.FPS = rate.Label()
	c.HighRate = rate.Float() >= 47

	c.Duration = parseFloat(video.Duration)
	if c.Duration <= 0 {
		c.Duration = parseFloat(pr.Format.Duration)
	}
	if n, err := strconv.ParseInt(video.NbFrames, 10, 64); err == nil && n > 0 {
		c.Frames = n
	} else {
		c.Frames = int64(math.Round(c.Duration * rate.Float()))
	}
	if c.Duration <= 0 && c.Frames > 0 {
		c.Duration = float64(c.Frames) / rate.Float()
	}

	// Sony metadata: sidecar first, then the copy embedded in the clip.
	var meta *sony.Meta
	if side := sony.SidecarPath(f.Path); side != "" {
		if m, err := sony.ReadSidecar(side); err == nil {
			meta, c.Sidecar = m, side
		} else {
			c.Warnings = append(c.Warnings, "sidecar unreadable: "+err.Error())
		}
	}
	metaSource := "sidecar"
	if meta == nil {
		if m, err := sony.ReadEmbedded(f.Path); err == nil {
			meta, metaSource = m, "embedded metadata"
		}
	}

	// Timecode. The value embedded in the file is what Avid reads, so it
	// wins; the sidecar is the fallback and a cross-check.
	tcBase, per := timecode.Base(rate)
	c.TCBase = tcBase
	// A container may count timecode at the picture rate (00-59 at 59.94p)
	// instead of the 30-frame base. MP4 says which on its timecode track.
	fullRate := false
	for _, s := range pr.Streams {
		if s.CodecTag == "tmcd" {
			if r, err := timecode.ParseRate(s.AvgFrameRate); err == nil && per > 1 && r.Nominal() == tcBase*per {
				fullRate = true
			}
		}
	}
	var start *timecode.TC
	var raw string
	for _, s := range embeddedTimecodes(pr) {
		if tc, err := parseEmbeddedTC(s, tcBase, per, fullRate); err == nil {
			start, raw, c.TCSource = &tc, s, "embedded"
			break
		}
	}
	if meta != nil && meta.StartTC != nil && meta.TCBase == tcBase {
		switch {
		case start == nil:
			start, c.TCSource = meta.StartTC, "sidecar"
		case start.Frames != meta.StartTC.Frames:
			// Before reporting a disagreement, see whether the other reading
			// of the embedded value (full-rate versus base-rate) agrees.
			if alt, err := parseEmbeddedTC(raw, tcBase, per, !fullRate); err == nil && alt.Frames == meta.StartTC.Frames {
				start = &alt
			} else {
				c.Warnings = append(c.Warnings, fmt.Sprintf("embedded timecode %s differs from sidecar %s; using embedded", start, meta.StartTC))
			}
		}
		if start.Frames == meta.StartTC.Frames && meta.StartTC.Drop && !start.Drop {
			// Some bodies leave the drop-frame flag out of the file but
			// record it in the Non-Real-Time metadata.
			start.Drop = true
		}
	}
	if start == nil {
		start, c.TCSource = &timecode.TC{Base: tcBase}, "none"
		c.Warnings = append(c.Warnings, "no timecode found; assuming 00:00:00:00")
	}
	c.Drop = start.Drop
	clock := timecode.NewClock(*start, rate)
	c.StartTC = start.String()
	c.EndTC = clock.EndExclusive(c.Frames).String()

	// Camera identity, capture rate and picture profile.
	if meta != nil {
		c.CameraModel, c.Serial = meta.Model, meta.Serial
		c.Camera = sony.FriendlyCamera(meta.Model)
		c.Gamma, c.Gamut = meta.Gamma, meta.Gamut
		if meta.CaptureFPS > 0 && meta.FormatFPS > 0 && math.Abs(meta.CaptureFPS-meta.FormatFPS) > 0.5 {
			c.CaptureFPS = meta.CaptureFPS
			c.SlowMotion = meta.CaptureFPS > meta.FormatFPS*1.4
		}
	}
	if c.Gamma == "" {
		switch video.ColorTransfer {
		case "arib-std-b67":
			c.Gamma = "hlg"
		case "smpte2084":
			c.Gamma = "pq"
		}
	}
	c.LogGamma = strings.Contains(strings.ToLower(c.Gamma), "log")
	if c.Camera == "" {
		for key, label := range opt.CameraMap {
			if strings.Contains(strings.ToLower(f.Path), strings.ToLower(key)) {
				c.Camera = label
				break
			}
		}
	}
	if c.Camera == "" {
		c.Camera = "Unknown camera"
	}

	// Wall-clock start of recording.
	zone := opt.Zone
	if zone == nil {
		zone = time.Local
	}
	switch {
	case meta != nil && !meta.Created.IsZero():
		c.Created, c.CreatedSource = meta.Created, metaSource
	default:
		if v := ffx.Tag(pr.Format.Tags, "creation_time"); v != "" {
			if tm, err := time.Parse(time.RFC3339Nano, v); err == nil {
				c.Created, c.CreatedSource = tm.In(zone), "container"
			}
		}
		if c.Created.IsZero() {
			if v := ffx.Tag(pr.Format.Tags, "modification_date"); v != "" { // MXF
				if tm, err := time.Parse(time.RFC3339Nano, v); err == nil {
					c.Created, c.CreatedSource = tm.In(zone), "container"
				}
			}
		}
		if c.Created.IsZero() {
			// A copied file keeps its modification time, which a camera sets
			// when recording stops.
			c.Created = st.ModTime().Add(-time.Duration(c.Duration * float64(time.Second))).In(zone)
			c.CreatedSource = "file time"
			c.Warnings = append(c.Warnings, "no recording date in metadata; using the file's modification time")
		}
	}
	if off, ok := opt.ClockOffset[c.Camera]; ok {
		c.Created = c.Created.Add(off)
	}
	c.Day = c.Created.Format("2006-01-02")
	return c, nil
}

// embeddedTimecodes lists candidate start timecodes in order of preference:
// the container, then the video stream, then any other stream (MP4 keeps it
// on a separate "tmcd" track).
func embeddedTimecodes(pr *ffx.ProbeResult) []string {
	var out []string
	add := func(tags map[string]string) {
		if v := ffx.Tag(tags, "timecode"); v != "" {
			out = append(out, v)
		}
	}
	add(pr.Format.Tags)
	for _, s := range pr.Streams {
		if s.CodecType == "video" {
			add(s.Tags)
		}
	}
	for _, s := range pr.Streams {
		if s.CodecType != "video" {
			add(s.Tags)
		}
	}
	return out
}

// parseEmbeddedTC parses a container timecode onto the 24/25/30 base.
// Files faster than 30 fps normally count timecode at half or quarter rate,
// but a container may count every picture frame instead (00-59 at 59.94p).
// fullRate says the value is known to be of that kind; otherwise it is
// treated so only when its frame field cannot be a base-rate value. Folding
// is done field by field, which is exact for drop-frame too: the four frame
// numbers dropped per minute at 60 are the two dropped at 30.
func parseEmbeddedTC(s string, base, per int, fullRate bool) (timecode.TC, error) {
	if per <= 1 {
		return timecode.Parse(s, base)
	}
	if !fullRate {
		if tc, err := timecode.Parse(s, base); err == nil {
			return tc, nil
		}
	}
	f := strings.FieldsFunc(strings.TrimSpace(s), func(r rune) bool { return r == ':' || r == ';' || r == '.' || r == ',' })
	if len(f) != 4 {
		return timecode.TC{}, fmt.Errorf("bad timecode %q", s)
	}
	var v [4]int
	for i, p := range f {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return timecode.TC{}, fmt.Errorf("bad timecode %q", s)
		}
		v[i] = n
	}
	return timecode.FromFields(v[0], v[1], v[2], v[3]/per, base, strings.ContainsAny(s, ";"))
}

func parseFloat(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}
