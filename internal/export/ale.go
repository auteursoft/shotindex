package export

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"shotindex/internal/model"
)

// The descriptive columns, in bin order. "Comments" is Avid's own column;
// the rest become custom columns.
var aleColumns = []string{
	"Shot Category", "Shot Kind", "Story Beat", "Shot Scale", "People", "Setting",
	"Sound", "Motion", "Light", "Keywords", "Event", "Clock Time", "Cam",
	"Capture FPS", "Gamma", "Audio QC", "Flags", "Comments",
}

type aleRow struct {
	name, tracks, start, end, id string
	cols                         map[string]string
}

func tracks(c *model.Clip) string {
	var b strings.Builder
	b.WriteString("V")
	n := c.AudioChannels
	if n > 16 {
		n = 16
	}
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "A%d", i)
	}
	return b.String()
}

func (o Options) idValue(c *model.Clip) string {
	switch o.IDValue {
	case "stem":
		return c.Name
	case "path":
		return c.Path
	}
	return c.SourceFile
}

func clipCommon(c *model.Clip, events map[string]*model.Event) map[string]string {
	m := map[string]string{
		"Clock Time": c.Created.Format("2006-01-02 15:04:05"),
		"Cam":        c.Camera,
		"Gamma":      c.Gamma,
		"Audio QC":   qcText(c),
	}
	if e := events[c.EventID]; e != nil {
		m["Event"] = e.Label
	}
	if c.CaptureFPS > 0 {
		m["Capture FPS"] = fmt.Sprintf("%.2f", c.CaptureFPS)
	}
	return m
}

// writeALE writes one ALE file. All rows must share a frame rate: the
// format has a single FPS heading.
func writeALE(path, fps string, rows []aleRow, o Options) error {
	eol := o.eol()
	format := o.AvidFormat
	if format == "" {
		format = "1080"
	}
	idCol := o.IDColumn
	if idCol == "" {
		idCol = "Source File"
	}
	var b strings.Builder
	b.WriteString("Heading" + eol)
	b.WriteString("FIELD_DELIM\tTABS" + eol)
	b.WriteString("VIDEO_FORMAT\t" + format + eol)
	b.WriteString("AUDIO_FORMAT\t48khz" + eol)
	b.WriteString("FPS\t" + fps + eol)
	b.WriteString(eol)
	b.WriteString("Column" + eol)
	header := append([]string{"Name", "Tracks", "Start", "End", idCol}, aleColumns...)
	b.WriteString(strings.Join(header, "\t") + eol)
	b.WriteString(eol)
	b.WriteString("Data" + eol)
	for _, r := range rows {
		fields := []string{avidText(r.name, 120), r.tracks, r.start, r.end, avidText(r.id, 250)}
		for _, col := range aleColumns {
			fields = append(fields, avidText(r.cols[col], 250))
		}
		b.WriteString(strings.Join(fields, "\t") + eol)
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// WriteALEs writes, per frame rate, one ALE describing whole clips (to merge
// into the master clips already in a bin) and one describing segments (to
// have Media Composer create a subclip per shot).
func WriteALEs(dir string, idx *model.Index, o Options) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	events := map[string]*model.Event{}
	for _, e := range idx.Events {
		events[e.ID] = e
	}
	clipRows := map[string][]aleRow{}
	segRows := map[string][]aleRow{}
	for _, c := range idx.Clips {
		if c.Error != "" || len(c.Segments) == 0 {
			continue
		}
		tr := tracks(c)
		cols := clipCommon(c, events)
		cols["Shot Category"] = dominant(c, func(s *model.Segment) string { return s.Category })
		cols["Shot Kind"] = shares(c, func(s *model.Segment) string { return s.Kind })
		cols["Story Beat"] = shares(c, func(s *model.Segment) string { return s.Beat })
		cols["Shot Scale"] = shares(c, func(s *model.Segment) string { return s.Scale })
		cols["People"] = shares(c, func(s *model.Segment) string { return s.People })
		cols["Setting"] = dominant(c, func(s *model.Segment) string { return s.Setting })
		cols["Sound"] = shares(c, func(s *model.Segment) string { return s.Audio })
		cols["Motion"] = shares(c, func(s *model.Segment) string { return s.Motion })
		cols["Light"] = dominant(c, func(s *model.Segment) string { return s.Light })
		cols["Keywords"] = unionKeywords(c, 14)
		cols["Flags"] = unionFlags(c)
		var desc []string
		for _, s := range c.Segments {
			if s.Description != "" && len(desc) < 3 {
				desc = append(desc, s.Description)
			}
		}
		cols["Comments"] = strings.Join(desc, " / ")
		if len(c.Segments) > 1 {
			cols["Comments"] = strings.TrimSpace(fmt.Sprintf("%d shots. %s", len(c.Segments), cols["Comments"]))
		}
		clipRows[c.FPS] = append(clipRows[c.FPS], aleRow{c.Name, tr, c.StartTC, c.EndTC, o.idValue(c), cols})

		for _, s := range c.Segments {
			sc := clipCommon(c, events)
			sc["Shot Category"] = s.Category
			sc["Shot Kind"] = s.Kind
			sc["Story Beat"] = s.Beat
			sc["Shot Scale"] = s.Scale
			sc["People"] = s.People
			sc["Setting"] = s.Setting
			sc["Sound"] = s.Audio
			sc["Motion"] = s.Motion
			sc["Light"] = s.Light
			sc["Keywords"] = strings.Join(s.Keywords, ", ")
			sc["Flags"] = strings.Join(s.Flags, ", ")
			sc["Comments"] = s.Description
			name := fmt.Sprintf("%s.%02d %s", c.Name, s.Index, s.Category)
			segRows[c.FPS] = append(segRows[c.FPS], aleRow{name, tr, s.StartTC, s.EndTC, o.idValue(c), sc})
		}
	}
	var written []string
	rates := make([]string, 0, len(clipRows))
	for fps := range clipRows {
		rates = append(rates, fps)
	}
	sort.Strings(rates)
	for _, fps := range rates {
		for _, f := range []struct {
			prefix string
			rows   []aleRow
		}{{"clips", clipRows[fps]}, {"subclips", segRows[fps]}} {
			p := filepath.Join(dir, fmt.Sprintf("%s_%sfps.ale", f.prefix, fps))
			if err := writeALE(p, fps, f.rows, o); err != nil {
				return written, err
			}
			written = append(written, p)
		}
	}
	return written, nil
}
