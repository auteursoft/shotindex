// Package sony reads the Non-Real-Time metadata that Sony cameras write for
// every clip: the "…M01.XML" sidecar next to the clip on the card, and the
// same XML document embedded in the clip file itself.
package sony

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"shotindex/internal/timecode"
)

// Meta is the subset of NonRealTimeMeta that shotindex uses.
type Meta struct {
	DurationFrames int64
	TCBase         int // tcFps of the LTC table
	HalfStep       bool
	StartTC        *timecode.TC
	Created        time.Time
	CaptureFPS     float64
	FormatFPS      float64
	VideoCodec     string
	Manufacturer   string
	Model          string
	Serial         string
	Gamma          string
	Gamut          string
	Lens           string
	AudioChannels  int
}

type nrtXML struct {
	XMLName  xml.Name `xml:"NonRealTimeMeta"`
	Duration struct {
		Value int64 `xml:"value,attr"`
	} `xml:"Duration"`
	Ltc struct {
		TCFps    int    `xml:"tcFps,attr"`
		HalfStep string `xml:"halfStep,attr"`
		Changes  []struct {
			FrameCount int64  `xml:"frameCount,attr"`
			Value      string `xml:"value,attr"`
			Status     string `xml:"status,attr"`
		} `xml:"LtcChange"`
	} `xml:"LtcChangeTable"`
	CreationDate struct {
		Value string `xml:"value,attr"`
	} `xml:"CreationDate"`
	VideoFormat struct {
		Frame struct {
			Codec      string `xml:"videoCodec,attr"`
			CaptureFps string `xml:"captureFps,attr"`
			FormatFps  string `xml:"formatFps,attr"`
		} `xml:"VideoFrame"`
	} `xml:"VideoFormat"`
	AudioFormat struct {
		Channels int `xml:"numOfChannel,attr"`
	} `xml:"AudioFormat"`
	Device struct {
		Manufacturer string `xml:"manufacturer,attr"`
		Model        string `xml:"modelName,attr"`
		Serial       string `xml:"serialNo,attr"`
	} `xml:"Device"`
	Lens struct {
		Model string `xml:"modelName,attr"`
	} `xml:"Lens"`
	Acquisition struct {
		Groups []struct {
			Name  string `xml:"name,attr"`
			Items []struct {
				Name  string `xml:"name,attr"`
				Value string `xml:"value,attr"`
			} `xml:"Item"`
		} `xml:"Group"`
	} `xml:"AcquisitionRecord"`
}

// Parse decodes a NonRealTimeMeta document.
func Parse(data []byte) (*Meta, error) {
	var x nrtXML
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("NonRealTimeMeta: %w", err)
	}
	m := &Meta{
		DurationFrames: x.Duration.Value,
		TCBase:         x.Ltc.TCFps,
		HalfStep:       strings.EqualFold(x.Ltc.HalfStep, "true"),
		VideoCodec:     x.VideoFormat.Frame.Codec,
		CaptureFPS:     parseFps(x.VideoFormat.Frame.CaptureFps),
		FormatFPS:      parseFps(x.VideoFormat.Frame.FormatFps),
		Manufacturer:   x.Device.Manufacturer,
		Model:          x.Device.Model,
		Serial:         x.Device.Serial,
		Lens:           x.Lens.Model,
		AudioChannels:  x.AudioFormat.Channels,
	}
	if v := x.CreationDate.Value; v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			m.Created = t
		}
	}
	if m.TCBase > 0 {
		for _, c := range x.Ltc.Changes {
			if c.FrameCount != 0 {
				continue
			}
			if tc, err := ParseLTC(c.Value, m.TCBase); err == nil {
				m.StartTC = &tc
			}
			break
		}
	}
	for _, g := range x.Acquisition.Groups {
		for _, it := range g.Items {
			switch it.Name {
			case "CaptureGammaEquation":
				m.Gamma = it.Value
			case "CaptureColorPrimaries":
				m.Gamut = it.Value
			}
		}
	}
	return m, nil
}

// ParseLTC decodes an LtcChange value. The eight hex digits are the four
// binary-coded-decimal bytes of an SMPTE ST 12 time address in the order
// frames, seconds, minutes, hours. Bit 0x40 of the frames byte is the
// drop-frame flag; the remaining high bits are flags and are masked off.
//
// Checked against a real 29.97p sidecar: "45511105" at frame 0 and
// "61061205" at frame 464 decode to 05:11:51;05 and 05:12:06;21, which are
// exactly 464 drop-frame frames apart.
func ParseLTC(v string, base int) (timecode.TC, error) {
	if len(v) != 8 {
		return timecode.TC{}, fmt.Errorf("bad LTC value %q", v)
	}
	var b [4]byte
	for i := range b {
		n, err := strconv.ParseUint(v[i*2:i*2+2], 16, 8)
		if err != nil {
			return timecode.TC{}, fmt.Errorf("bad LTC value %q", v)
		}
		b[i] = byte(n)
	}
	bcd := func(x byte) (int, error) {
		hi, lo := int(x>>4), int(x&0x0f)
		if lo > 9 {
			return 0, errors.New("bad BCD digit")
		}
		return hi*10 + lo, nil
	}
	drop := b[0]&0x40 != 0
	f, e1 := bcd(b[0] & 0x3f)
	s, e2 := bcd(b[1] & 0x7f)
	m, e3 := bcd(b[2] & 0x7f)
	h, e4 := bcd(b[3] & 0x3f)
	if err := errors.Join(e1, e2, e3, e4); err != nil {
		return timecode.TC{}, fmt.Errorf("bad LTC value %q", v)
	}
	return timecode.FromFields(h, m, s, f, base, drop)
}

// parseFps reads "23.98p", "59.94p", "119.88p", "50i".
func parseFps(s string) float64 {
	s = strings.TrimRight(strings.TrimSpace(s), "pPiI")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	switch {
	case f > 23.9 && f < 23.99:
		return 24000.0 / 1001
	case f > 29.9 && f < 29.99:
		return 30000.0 / 1001
	case f > 59.9 && f < 59.99:
		return 60000.0 / 1001
	case f > 119.8 && f < 119.99:
		return 120000.0 / 1001
	}
	return f
}

// SidecarPath returns the path of the XML sidecar for a clip, or "" if none
// exists. Sony names it <clip stem>M01.XML in the clip's own directory.
func SidecarPath(clip string) string {
	dir := filepath.Dir(clip)
	stem := strings.TrimSuffix(filepath.Base(clip), filepath.Ext(clip))
	want := strings.ToUpper(stem + "M01.XML")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.ToUpper(e.Name()) == want {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// ReadSidecar parses a sidecar file.
func ReadSidecar(path string) (*Meta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

const (
	openTag  = "<NonRealTimeMeta"
	closeTag = "</NonRealTimeMeta>"
)

// ReadEmbedded looks for the NonRealTimeMeta document that Sony also stores
// inside the clip file, so camera and timecode survive when a clip was copied
// off the card without its sidecar. Rather than walk two container formats,
// it searches the head and tail of the file for the document itself: Sony
// writes it as plain UTF-8 text, in XAVC S MP4 near the end of the file.
func ReadEmbedded(path string) (*Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const window = 4 << 20
	try := func(off, n int64) *Meta {
		if n <= 0 {
			return nil
		}
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
			return nil
		}
		i := bytes.LastIndex(buf, []byte(openTag))
		if i < 0 {
			return nil
		}
		j := bytes.Index(buf[i:], []byte(closeTag))
		if j < 0 {
			return nil
		}
		m, err := Parse(buf[i : i+j+len(closeTag)])
		if err != nil {
			return nil
		}
		return m
	}
	size := st.Size()
	tail := int64(window)
	if tail > size {
		tail = size
	}
	if m := try(size-tail, tail); m != nil {
		return m, nil
	}
	if size > tail {
		head := int64(window)
		if head > size-tail {
			head = size - tail
		}
		if m := try(0, head); m != nil {
			return m, nil
		}
	}
	return nil, errors.New("no embedded NonRealTimeMeta")
}

// FriendlyCamera maps a Sony model name to the name people use.
func FriendlyCamera(model string) string {
	m := strings.ToUpper(strings.TrimSpace(model))
	switch {
	case m == "":
		return ""
	case strings.HasPrefix(m, "ILME-FX6"):
		return "FX6"
	case strings.HasPrefix(m, "ILME-FX30"):
		return "FX30"
	case strings.HasPrefix(m, "ILME-FX3"):
		return "FX3"
	case strings.HasPrefix(m, "ILME-FX9"):
		return "FX9"
	case strings.HasPrefix(m, "ILCE-7RM5"):
		return "A7R V"
	case strings.HasPrefix(m, "ILCE-7RM4"):
		return "A7R IV"
	case strings.HasPrefix(m, "ILCE-7RM3"):
		return "A7R III"
	case strings.HasPrefix(m, "ILCE-1M2"):
		return "A1 II"
	case m == "ILCE-1":
		return "A1"
	case strings.HasPrefix(m, "ILCE-7SM3"):
		return "A7S III"
	case strings.HasPrefix(m, "ILCE-7M4"):
		return "A7 IV"
	case strings.HasPrefix(m, "ILCE-9M3"):
		return "A9 III"
	}
	return model
}
