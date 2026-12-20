package export

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"shotindex/internal/model"
)

// WriteJSON writes the whole index.
func WriteJSON(path string, idx *model.Index) error {
	data, err := json.MarshalIndent(idx, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ReadJSON loads an index written by WriteJSON.
func ReadJSON(path string) (*model.Index, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var idx model.Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, err
	}
	return &idx, nil
}

// WriteCSV writes clips.csv and segments.csv.
func WriteCSV(clipsPath, segsPath string, idx *model.Index) error {
	events := map[string]*model.Event{}
	for _, e := range idx.Events {
		events[e.ID] = e
	}
	cf, err := os.Create(clipsPath)
	if err != nil {
		return err
	}
	defer cf.Close()
	cw := csv.NewWriter(cf)
	cw.Write([]string{"clip", "source_file", "camera", "camera_model", "day", "event", "clock_time", "start_tc", "end_tc", "duration_s", "fps",
		"capture_fps", "resolution", "codec", "gamma", "audio_channels", "segments", "categories", "sound", "audio_qc", "analysed_from", "warnings", "path"})
	sf, err := os.Create(segsPath)
	if err != nil {
		return err
	}
	defer sf.Close()
	sw := csv.NewWriter(sf)
	sw.Write([]string{"clip", "segment", "camera", "day", "event", "clock_time", "start_tc", "end_tc", "duration_s", "category", "kind", "beat",
		"scale", "people", "setting", "sound", "motion", "light", "faces", "keywords", "description", "flags", "thumbnail", "source_file", "path"})
	for _, c := range idx.Clips {
		ev := ""
		if e := events[c.EventID]; e != nil {
			ev = e.Label
		}
		capture := ""
		if c.CaptureFPS > 0 {
			capture = fmt.Sprintf("%.2f", c.CaptureFPS)
		}
		from := "original"
		if c.Proxy != "" {
			from = "camera proxy"
		}
		warn := strings.Join(c.Warnings, "; ")
		if c.Error != "" {
			warn = "ERROR: " + c.Error
		}
		cw.Write([]string{c.Name, c.SourceFile, c.Camera, c.CameraModel, c.Day, ev, c.Created.Format("2006-01-02 15:04:05"), c.StartTC, c.EndTC,
			fmt.Sprintf("%.2f", c.Duration), c.FPS, capture, fmt.Sprintf("%dx%d", c.Width, c.Height), c.VideoCodec, c.Gamma,
			fmt.Sprint(c.AudioChannels), fmt.Sprint(len(c.Segments)),
			shares(c, func(s *model.Segment) string { return s.Category }),
			shares(c, func(s *model.Segment) string { return s.Audio }), qcText(c), from, warn, c.Path})
		for _, s := range c.Segments {
			at := c.Created.Add(secs(s.Start))
			sw.Write([]string{c.Name, fmt.Sprint(s.Index), c.Camera, c.Day, ev, at.Format("15:04:05"), s.StartTC, s.EndTC,
				fmt.Sprintf("%.2f", s.End-s.Start), s.Category, s.Kind, s.Beat, s.Scale, s.People, s.Setting, s.Audio, s.Motion, s.Light,
				fmt.Sprint(s.Faces), strings.Join(s.Keywords, ", "), s.Description, strings.Join(s.Flags, ", "), s.Thumb, c.SourceFile, c.Path})
		}
	}
	cw.Flush()
	sw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}
	return sw.Error()
}
