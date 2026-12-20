// Package export writes the index in the forms an editor uses: Avid Log
// Exchange files and marker lists for Media Composer, CSV for spreadsheets,
// JSON for other tools and a self-contained HTML page for browsing.
package export

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"shotindex/internal/model"
)

// Options controls the Avid-facing output.
type Options struct {
	// AvidFormat is the ALE VIDEO_FORMAT heading: 1080, 720, CUSTOM (UHD), NTSC or PAL.
	AvidFormat string
	// IDColumn is the bin column Avid matches on: "Source File" for linked
	// file-based clips, "Tape" for clips that carry a tape name.
	IDColumn string
	// IDValue chooses what goes in it: "file" (C0001.MP4), "stem" (C0001) or "path".
	IDValue string
	// CRLF selects Windows line endings.
	CRLF bool
	// User is the name written on markers.
	User string
}

func (o Options) eol() string {
	if o.CRLF {
		return "\r\n"
	}
	return "\n"
}

var asciiFold = strings.NewReplacer(
	"–", "-", "—", "-", "‘", "'", "’", "'", "“", "\"", "”", "\"", "…", "...", "·", "-", "×", "x", "é", "e", "è", "e", "ê", "e",
	"á", "a", "à", "a", "â", "a", "ä", "a", "í", "i", "ï", "i", "ó", "o", "ô", "o", "ö", "o", "ú", "u", "ü", "u", "ñ", "n", "ç", "c",
)

// avidText makes a value safe for a tab-delimited Avid text file: one line,
// no tabs, plain ASCII, bounded length.
func avidText(s string, limit int) string {
	s = asciiFold.Replace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case r > unicode.MaxASCII || r < 0x20:
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	s = strings.Join(strings.Fields(b.String()), " ")
	if len(s) > limit {
		s = strings.TrimSpace(s[:limit])
	}
	return s
}

func safeFileName(s string) string {
	s = avidText(s, 80)
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, s)
}

// SegmentComment is the one-line description used for markers and comments.
func SegmentComment(s *model.Segment) string {
	parts := []string{s.Category}
	if s.Beat != "" && s.Kind != "" && s.Kind != s.Category {
		parts = append(parts, s.Kind)
	}
	for _, v := range []string{s.Scale, peopleText(s.People), s.Setting} {
		if v != "" {
			parts = append(parts, v)
		}
	}
	if s.Audio != "" {
		parts = append(parts, "sound: "+s.Audio)
	}
	if s.Motion != "" {
		parts = append(parts, s.Motion)
	}
	out := strings.Join(parts, " | ")
	if s.Description != "" {
		out += " | " + s.Description
	}
	return out
}

func peopleText(p string) string {
	switch p {
	case "":
		return ""
	case "none":
		return "no people"
	case "one":
		return "one person"
	case "two":
		return "two people"
	}
	return "group"
}

// qcText joins the per-channel audio notes of a clip.
func qcText(c *model.Clip) string {
	var parts []string
	for _, q := range c.AudioQC {
		if len(q.Notes) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("ch%d: %s", q.Channel, strings.Join(q.Notes, ", ")))
	}
	return strings.Join(parts, "; ")
}

// shares renders the make-up of a clip by some segment attribute, weighted
// by duration: "speech 70%, music 30%".
func shares(c *model.Clip, get func(*model.Segment) string) string {
	dur := map[string]float64{}
	var total float64
	for _, s := range c.Segments {
		if v := get(s); v != "" {
			dur[v] += s.End - s.Start
			total += s.End - s.Start
		}
	}
	if total == 0 {
		return ""
	}
	keys := make([]string, 0, len(dur))
	for k := range dur {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if dur[keys[i]] != dur[keys[j]] {
			return dur[keys[i]] > dur[keys[j]]
		}
		return keys[i] < keys[j]
	})
	if len(keys) == 1 {
		return keys[0]
	}
	var parts []string
	for i, k := range keys {
		if i >= 4 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d%%", k, int(100*dur[k]/total+0.5)))
	}
	return strings.Join(parts, ", ")
}

// dominant returns the value that covers the most running time.
func dominant(c *model.Clip, get func(*model.Segment) string) string {
	dur := map[string]float64{}
	best := ""
	for _, s := range c.Segments {
		v := get(s)
		if v == "" {
			continue
		}
		dur[v] += s.End - s.Start
		if best == "" || dur[v] > dur[best] || (dur[v] == dur[best] && v < best) {
			best = v
		}
	}
	return best
}

func unionKeywords(c *model.Clip, limit int) string {
	seen := map[string]bool{}
	var out []string
	for _, s := range c.Segments {
		for _, k := range s.Keywords {
			if !seen[k] && len(out) < limit {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return strings.Join(out, ", ")
}

func unionFlags(c *model.Clip) string {
	seen := map[string]bool{}
	var out []string
	for _, s := range c.Segments {
		for _, f := range s.Flags {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return strings.Join(out, ", ")
}

func secs(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }
