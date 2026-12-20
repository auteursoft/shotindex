package events

import (
	"testing"
	"time"

	"shotindex/internal/model"
)

func TestGroup(t *testing.T) {
	zone := time.FixedZone("CDT", -5*3600)
	at := func(day, h, m int) time.Time { return time.Date(2026, 6, day, h, m, 0, 0, zone) }
	mk := func(id, cam, serial string, tm time.Time, dur float64) *model.Clip {
		return &model.Clip{ID: id, Path: id, Camera: cam, Serial: serial, Created: tm, Duration: dur, Day: tm.Format("2006-01-02"),
			Segments: []*model.Segment{{Start: 0, End: dur, Category: "speech"}}}
	}
	clips := []*model.Clip{
		mk("c", "A7R V", "111", at(13, 15, 31), 60),
		mk("a", "FX6", "", at(13, 15, 0), 2400),     // a 40-minute take
		mk("b", "A7R V", "222", at(13, 15, 45), 30), // starts after the FX6 take ends, within the gap
		mk("d", "FX6", "", at(13, 19, 0), 60),
		mk("e", "FX6", "", at(20, 14, 0), 60), // the other wedding
	}
	DisambiguateCameras(clips)
	if clips[0].Camera != "A7R V #111" || clips[2].Camera != "A7R V #222" || clips[1].Camera != "FX6" {
		t.Errorf("camera labels: %q %q %q", clips[0].Camera, clips[2].Camera, clips[1].Camera)
	}
	ev := Group(clips, 10*time.Minute)
	if len(ev) != 3 {
		t.Fatalf("got %d events", len(ev))
	}
	if ev[0].ID != "D1-E01" || len(ev[0].ClipIDs) != 3 || ev[1].ID != "D1-E02" || ev[2].ID != "D2-E01" {
		t.Errorf("events: %+v %+v %+v", ev[0], ev[1], ev[2])
	}
	if ev[0].Label != "D1-E01 15:00–15:45" || ev[0].Summary != "speech 100%" || len(ev[0].Cameras) != 3 {
		t.Errorf("first event: %q %q %v", ev[0].Label, ev[0].Summary, ev[0].Cameras)
	}
	if clips[4].EventID != "D2-E01" {
		t.Errorf("second wedding: %s", clips[4].EventID)
	}
}
