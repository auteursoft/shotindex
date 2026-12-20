// Package timecode implements SMPTE ST 12 timecode arithmetic for the frame
// rates Sony cameras record: 23.976, 24, 25, 29.97 (drop and non-drop), 30,
// and the high-frame-rate multiples 50, 59.94, 100 and 119.88.
//
// Timecode always counts at a base of 24, 25 or 30. A 59.94p file therefore
// has two picture frames per timecode frame and a 119.88p file has four; that
// is how Sony writes the timecode track and how Avid reads it.
package timecode

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Rate is an exact picture frame rate, e.g. 24000/1001.
type Rate struct {
	Num int `json:"num"`
	Den int `json:"den"`
}

// Float returns the rate in frames per second.
func (r Rate) Float() float64 {
	if r.Den == 0 {
		return 0
	}
	return float64(r.Num) / float64(r.Den)
}

// Valid reports whether the rate is usable.
func (r Rate) Valid() bool { return r.Num > 0 && r.Den > 0 }

// ParseRate parses ffprobe's "24000/1001" notation.
func ParseRate(s string) (Rate, error) {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f <= 0 {
			return Rate{}, fmt.Errorf("bad frame rate %q", s)
		}
		return FromFloat(f), nil
	}
	n, err1 := strconv.Atoi(a)
	d, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || n <= 0 || d <= 0 {
		return Rate{}, fmt.Errorf("bad frame rate %q", s)
	}
	return Rate{n, d}, nil
}

// FromFloat maps a floating point rate onto the nearest broadcast rate.
func FromFloat(f float64) Rate {
	n := math.Round(f)
	if math.Abs(f-n) < 0.005 {
		return Rate{int(n), 1}
	}
	return Rate{int(math.Round(f*1001/1000)) * 1000, 1001}
}

// Nominal is the rounded integer rate: 24 for 23.976, 60 for 59.94.
func (r Rate) Nominal() int { return int(math.Round(r.Float())) }

// IsNTSC reports whether the rate is a 1000/1001 rate.
func (r Rate) IsNTSC() bool {
	f := r.Float()
	return math.Abs(f-math.Round(f)) > 0.005
}

// Label is the conventional label Avid uses in an ALE heading.
func (r Rate) Label() string {
	f := r.Float()
	switch {
	case math.Abs(f-23.976) < 0.01:
		return "23.976"
	case math.Abs(f-29.97) < 0.01:
		return "29.97"
	case math.Abs(f-59.94) < 0.01:
		return "59.94"
	case math.Abs(f-119.88) < 0.02:
		return "119.88"
	case math.Abs(f-47.952) < 0.01:
		return "47.952"
	}
	if math.Abs(f-math.Round(f)) < 0.005 {
		return strconv.Itoa(int(math.Round(f)))
	}
	return strconv.FormatFloat(f, 'f', 3, 64)
}

// Base returns the timecode counting base (24, 25 or 30) for a picture rate
// and the number of picture frames that share one timecode frame.
func Base(r Rate) (base, framesPerTC int) {
	n := r.Nominal()
	switch {
	case n <= 30:
		return n, 1
	case n%30 == 0:
		return 30, n / 30
	case n%25 == 0:
		return 25, n / 25
	case n%24 == 0:
		return 24, n / 24
	}
	return n, 1
}

// TC is a timecode value: a count of timecode frames since 00:00:00:00 at a
// given base, with or without drop-frame numbering.
type TC struct {
	Frames int64 // timecode frames since midnight
	Base   int   // 24, 25 or 30
	Drop   bool  // drop-frame numbering (only meaningful at base 30)
}

// Parse reads "HH:MM:SS:FF" or drop-frame "HH:MM:SS;FF" at the given base.
func Parse(s string, base int) (TC, error) {
	s = strings.TrimSpace(s)
	if len(s) < 11 {
		return TC{}, fmt.Errorf("bad timecode %q", s)
	}
	drop := strings.ContainsAny(s[len(s)-3:len(s)-2], ";.,")
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == ';' || r == '.' || r == ',' })
	if len(f) != 4 {
		return TC{}, fmt.Errorf("bad timecode %q", s)
	}
	var v [4]int
	for i, p := range f {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return TC{}, fmt.Errorf("bad timecode %q", s)
		}
		v[i] = n
	}
	return FromFields(v[0], v[1], v[2], v[3], base, drop)
}

// FromFields builds a TC from its displayed fields.
func FromFields(h, m, s, f, base int, drop bool) (TC, error) {
	if base <= 0 {
		return TC{}, fmt.Errorf("bad timecode base %d", base)
	}
	if drop && base != 30 {
		drop = false
	}
	if m > 59 || s > 59 || f >= base {
		return TC{}, fmt.Errorf("timecode field out of range: %02d:%02d:%02d:%02d at base %d", h, m, s, f, base)
	}
	n := int64(((h*60+m)*60+s)*base + f)
	if drop {
		tm := int64(h*60 + m)
		n -= 2 * (tm - tm/10)
	}
	return TC{Frames: n, Base: base, Drop: drop}, nil
}

// Add returns the timecode n timecode-frames later, wrapping at 24 hours.
func (t TC) Add(n int64) TC {
	day := int64(24*60*60) * int64(t.Base)
	if t.Drop {
		day = 24 * 6 * 17982
	}
	t.Frames = ((t.Frames+n)%day + day) % day
	return t
}

// Fields returns the displayed hour, minute, second and frame.
func (t TC) Fields() (h, m, s, f int) {
	n := t.Frames
	b := int64(t.Base)
	if t.Drop {
		// 17982 frames per ten minutes, 1798 per dropped minute.
		d, r := n/17982, n%17982
		n += 18 * d
		if r >= 2 {
			n += 2 * ((r - 2) / 1798)
		}
	}
	f = int(n % b)
	n /= b
	s = int(n % 60)
	n /= 60
	m = int(n % 60)
	h = int(n / 60 % 24)
	return
}

// String renders "HH:MM:SS:FF", or "HH:MM:SS;FF" for drop-frame.
func (t TC) String() string {
	h, m, s, f := t.Fields()
	sep := ":"
	if t.Drop {
		sep = ";"
	}
	return fmt.Sprintf("%02d:%02d:%02d%s%02d", h, m, s, sep, f)
}

// Clock maps picture time inside a clip onto its timecode.
type Clock struct {
	Start       TC
	Rate        Rate
	FramesPerTC int
}

// NewClock builds the mapping for a clip that starts at start.
func NewClock(start TC, r Rate) Clock {
	_, per := Base(r)
	return Clock{Start: start, Rate: r, FramesPerTC: per}
}

// FrameAt is the picture frame index displayed at t seconds into the clip.
func (c Clock) FrameAt(sec float64) int64 {
	if sec < 0 {
		sec = 0
	}
	return int64(math.Floor(sec*c.Rate.Float() + 1e-6))
}

// AtFrame is the timecode of a picture frame index.
func (c Clock) AtFrame(frame int64) TC {
	per := int64(c.FramesPerTC)
	if per < 1 {
		per = 1
	}
	return c.Start.Add(frame / per)
}

// At is the timecode t seconds into the clip.
func (c Clock) At(sec float64) TC { return c.AtFrame(c.FrameAt(sec)) }

// EndExclusive is the Avid-style End timecode for a clip of n picture frames:
// the timecode of the first frame after the clip. A trailing partial timecode
// frame (odd frame count at 59.94p) rounds up so the range covers the clip.
func (c Clock) EndExclusive(frames int64) TC {
	per := int64(c.FramesPerTC)
	if per < 1 {
		per = 1
	}
	return c.Start.Add((frames + per - 1) / per)
}
