// Package events groups clips from all cameras into the moments of the day:
// clips whose recordings fall close together in wall-clock time belong to
// the same event. Ordered by time, the events are the skeleton of the story.
package events

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"shotindex/internal/model"
)

// DisambiguateCameras appends part of the serial number to the camera label
// when two bodies of the same model were used.
func DisambiguateCameras(clips []*model.Clip) {
	serials := map[string]map[string]bool{}
	for _, c := range clips {
		if c.Serial == "" {
			continue
		}
		if serials[c.Camera] == nil {
			serials[c.Camera] = map[string]bool{}
		}
		serials[c.Camera][c.Serial] = true
	}
	for _, c := range clips {
		if len(serials[c.Camera]) > 1 && c.Serial != "" {
			tail := c.Serial
			if len(tail) > 4 {
				tail = tail[len(tail)-4:]
			}
			c.Camera = c.Camera + " #" + tail
		}
	}
}

// Group assigns every clip to an event and returns the events in order. A
// new event starts when no camera has been recording for longer than gap.
func Group(clips []*model.Clip, gap time.Duration) []*model.Event {
	// Clips that could not be read have no recording time and stay out.
	var sorted []*model.Clip
	for _, c := range clips {
		if c.Error == "" {
			sorted = append(sorted, c)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Created.Equal(sorted[j].Created) {
			return sorted[i].Created.Before(sorted[j].Created)
		}
		return sorted[i].Path < sorted[j].Path
	})
	var events []*model.Event
	var cur *model.Event
	dayNo, evNo := 0, 0
	lastDay := ""
	for _, c := range sorted {
		end := c.Created.Add(time.Duration(c.Duration * float64(time.Second)))
		if c.Day != lastDay {
			dayNo++
			evNo = 0
			lastDay = c.Day
			cur = nil
		}
		if cur == nil || c.Created.Sub(cur.End) > gap {
			evNo++
			cur = &model.Event{ID: fmt.Sprintf("D%d-E%02d", dayNo, evNo), Day: c.Day, Start: c.Created, End: end}
			events = append(events, cur)
		}
		if end.After(cur.End) {
			cur.End = end
		}
		cur.ClipIDs = append(cur.ClipIDs, c.ID)
		cur.Duration += c.Duration
		c.EventID = cur.ID
		found := false
		for _, cam := range cur.Cameras {
			if cam == c.Camera {
				found = true
			}
		}
		if !found {
			cur.Cameras = append(cur.Cameras, c.Camera)
		}
	}
	byID := map[string]*model.Clip{}
	for _, c := range clips {
		byID[c.ID] = c
	}
	for _, e := range events {
		sort.Strings(e.Cameras)
		e.Label = fmt.Sprintf("%s %s–%s", e.ID, e.Start.Format("15:04"), e.End.Format("15:04"))
		e.Summary = summarise(e, byID)
	}
	return events
}

// summarise names the categories that make up most of an event.
func summarise(e *model.Event, byID map[string]*model.Clip) string {
	dur := map[string]float64{}
	var total float64
	for _, id := range e.ClipIDs {
		for _, s := range byID[id].Segments {
			dur[s.Category] += s.End - s.Start
			total += s.End - s.Start
		}
	}
	if total == 0 {
		return ""
	}
	type kv struct {
		k string
		v float64
	}
	var list []kv
	for k, v := range dur {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	var parts []string
	for i, x := range list {
		if i >= 3 || x.v/total < 0.1 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d%%", x.k, int(100*x.v/total+0.5)))
	}
	return strings.Join(parts, ", ")
}
