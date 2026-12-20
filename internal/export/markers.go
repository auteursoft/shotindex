package export

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"shotindex/internal/model"
)

// Avid marker colours.
var beatColour = map[string]string{
	"establishing": "cyan", "details": "cyan", "getting-ready": "cyan", "guests-arriving": "cyan",
	"processional": "green", "ceremony": "green", "kiss-recessional": "green",
	"first-look": "blue", "portraits-couple": "blue", "portraits-group": "blue", "interview": "blue",
	"cocktail-hour": "yellow", "reception-entrance": "yellow", "speeches-toasts": "yellow", "dinner": "yellow",
	"cake-cutting": "yellow", "bouquet-garter": "yellow", "send-off": "yellow",
	"first-dance": "magenta", "parent-dances": "magenta", "dancing": "magenta",
	"unusable": "black", "other": "white",
	// kinds
	"speech": "green", "music": "magenta", "crowd": "yellow", "b-roll": "cyan", "slow-motion": "blue", "non-content": "black",
}

// MarkerColour returns the marker colour for a category.
func MarkerColour(category string) string {
	if c, ok := beatColour[category]; ok {
		return c
	}
	return "white"
}

// WriteMarkers writes one Media Composer marker file per clip, with a
// marker at the first frame of each segment. The layout is the one Media
// Composer itself exports: user, timecode, track, colour, comment, then a
// "1", an empty field and the colour again, separated by tabs.
func WriteMarkers(dir string, idx *model.Index, o Options) (int, error) {
	user := o.User
	if user == "" {
		user = "shotindex"
	}
	eol := o.eol()
	used := map[string]bool{}
	n := 0
	for _, c := range idx.Clips {
		if c.Error != "" || len(c.Segments) == 0 {
			continue
		}
		sub := filepath.Join(dir, safeFileName(c.Day), safeFileName(c.Camera))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return n, err
		}
		path := filepath.Join(sub, safeFileName(c.Name)+".txt")
		if used[strings.ToLower(path)] {
			path = filepath.Join(sub, safeFileName(c.Name)+"_"+c.ID+".txt")
		}
		used[strings.ToLower(path)] = true
		var b strings.Builder
		for _, s := range c.Segments {
			colour := MarkerColour(s.Category)
			fmt.Fprintf(&b, "%s\t%s\tV1\t%s\t%s\t1\t\t%s%s", user, s.StartTC, colour, avidText(SegmentComment(s), 250), colour, eol)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
