// Package model holds the data types shared by every stage of shotindex and
// written to index.json.
package model

import (
	"time"

	"shotindex/internal/timecode"
)

// Index is the complete result of a scan.
type Index struct {
	Tool      string    `json:"tool"`
	Version   string    `json:"version"`
	Generated time.Time `json:"generated"`
	Roots     []string  `json:"roots"`
	Vision    string    `json:"vision,omitempty"` // model name when a vision model labelled the footage
	Clips     []*Clip   `json:"clips"`
	Events    []*Event  `json:"events"`
}

// Clip is one camera-original file.
type Clip struct {
	ID         string `json:"id"`          // stable short hash of the path
	Name       string `json:"name"`        // file name without extension, the default Avid clip name
	SourceFile string `json:"source_file"` // file name with extension
	Path       string `json:"path"`
	RelPath    string `json:"rel_path"`
	Root       string `json:"root"`
	Size       int64  `json:"size"`
	ModTime    int64  `json:"mod_time"`

	Camera      string `json:"camera"`       // friendly label, e.g. "FX6" or "A7R V"
	CameraModel string `json:"camera_model"` // Sony model name, e.g. "ILME-FX6V"
	Serial      string `json:"serial,omitempty"`

	Container  string        `json:"container"`
	VideoCodec string        `json:"video_codec"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	PixFmt     string        `json:"pix_fmt"`
	Rate       timecode.Rate `json:"rate"`
	FPS        string        `json:"fps"`
	CaptureFPS float64       `json:"capture_fps,omitempty"` // sensor rate when it differs (S&Q)
	SlowMotion bool          `json:"slow_motion,omitempty"` // captured faster than it plays
	HighRate   bool          `json:"high_rate,omitempty"`   // 50p or faster in real time
	Gamma      string        `json:"gamma,omitempty"`
	Gamut      string        `json:"gamut,omitempty"`
	LogGamma   bool          `json:"log_gamma,omitempty"`

	Duration float64 `json:"duration"`
	Frames   int64   `json:"frames"`
	StartTC  string  `json:"start_tc"`
	EndTC    string  `json:"end_tc"` // exclusive, as in an Avid bin
	TCBase   int     `json:"tc_base"`
	Drop     bool    `json:"drop_frame"`
	TCSource string  `json:"tc_source"` // "embedded", "sidecar" or "none"

	Created       time.Time `json:"created"` // wall-clock start of recording, camera clock
	CreatedSource string    `json:"created_source"`

	AudioStreams  int `json:"audio_streams"`
	AudioChannels int `json:"audio_channels"`

	Sidecar string `json:"sidecar,omitempty"`
	Proxy   string `json:"proxy,omitempty"`

	Day     string `json:"day"` // local shooting date, YYYY-MM-DD
	EventID string `json:"event_id"`

	AudioQC  []ChannelQC `json:"audio_qc,omitempty"`
	Segments []*Segment  `json:"segments"`
	Warnings []string    `json:"warnings,omitempty"`
	Error    string      `json:"error,omitempty"`
}

// Clock returns the clip's timecode mapping.
func (c *Clip) Clock() timecode.Clock {
	tc, err := timecode.Parse(c.StartTC, c.TCBase)
	if err != nil {
		tc = timecode.TC{Base: c.TCBase}
	}
	tc.Drop = c.Drop
	return timecode.NewClock(tc, c.Rate)
}

// ChannelQC is a level and fault report for one audio channel, meant as a
// to-do list for iZotope RX.
type ChannelQC struct {
	Channel   int      `json:"channel"` // 1-based
	PeakDB    float64  `json:"peak_db"`
	RMSDB     float64  `json:"rms_db"`
	FloorDB   float64  `json:"floor_db"`   // 3rd percentile of 100 ms RMS: the level between words
	ClipRuns  int      `json:"clip_runs"`  // runs of 3+ consecutive full-scale samples
	HumDB     float64  `json:"hum_db"`     // mains hum above its neighbourhood, dB
	HumHz     int      `json:"hum_hz"`     // 50 or 60 when HumDB is significant
	RumblePct float64  `json:"rumble_pct"` // share of energy below 80 Hz
	Dead      bool     `json:"dead"`
	Notes     []string `json:"notes,omitempty"`
}

// Segment is a stretch of one clip with a consistent description.
type Segment struct {
	Index   int     `json:"index"` // 1-based within the clip
	Start   float64 `json:"start"` // seconds from the start of the clip
	End     float64 `json:"end"`
	StartTC string  `json:"start_tc"`
	EndTC   string  `json:"end_tc"` // exclusive

	Category string `json:"category"` // Beat when a vision model supplied one, else Kind
	Kind     string `json:"kind"`     // signal-based class
	Beat     string `json:"beat,omitempty"`
	Scale    string `json:"scale,omitempty"`
	People   string `json:"people,omitempty"`
	Setting  string `json:"setting,omitempty"`
	Audio    string `json:"audio"`
	Motion   string `json:"motion"`
	Light    string `json:"light"`

	AudioMix    map[string]float64 `json:"audio_mix,omitempty"` // share of the segment per audio class
	Faces       int                `json:"faces"`               // typical number of faces found
	FaceSize    float64            `json:"face_size,omitempty"` // largest face height / frame height
	Description string             `json:"description,omitempty"`
	Keywords    []string           `json:"keywords,omitempty"`
	Flags       []string           `json:"flags,omitempty"`
	Thumb       string             `json:"thumb,omitempty"` // path relative to the output directory
	ThumbTime   float64            `json:"thumb_time"`
}

// Event is a group of clips, from any camera, shot close together in time.
type Event struct {
	ID       string    `json:"id"` // e.g. "D1-E03"
	Day      string    `json:"day"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Label    string    `json:"label"`
	Summary  string    `json:"summary"`
	ClipIDs  []string  `json:"clip_ids"`
	Cameras  []string  `json:"cameras"`
	Duration float64   `json:"duration"` // summed clip duration
}
