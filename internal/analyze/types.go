// Package analyze decodes a clip once for picture and once for sound and
// reduces both to small per-sample feature records. Everything downstream
// (segmentation, classification, export) works from these records, so they
// are what gets cached between runs.
package analyze

import "shotindex/internal/model"

// Options controls the signal analysis.
type Options struct {
	Step        float64 // seconds between analysed picture samples
	KeepEvery   float64 // seconds between frames kept as JPEG for thumbnails and the vision model
	Faces       bool    // run the built-in face detector
	FullDecode  bool    // decode every frame instead of keyframes only
	JPEGQuality int
}

// Analysis frame geometry. Frames are letterboxed into this size.
const (
	FrameW = 640
	FrameH = 360
	smallW = 160 // FrameW / 4, for colour statistics
	smallH = 90
	tinyW  = 80 // FrameW / 8, for motion
	tinyH  = 45
)

// Frame is the feature record of one analysed picture sample.
type Frame struct {
	T        float64 `json:"t"`            // seconds from the start of the clip
	Luma     float32 `json:"y"`            // mean luma, 0..1, display-referred
	Lo       float32 `json:"lo"`           // 5th percentile luma
	Hi       float32 `json:"hi"`           // 95th percentile luma
	Sat      float32 `json:"s"`            // mean saturation, 0..1
	Warm     float32 `json:"w"`            // red minus blue balance, -1..1
	Diff     float32 `json:"d"`            // mean absolute luma change since the previous sample, 0..255
	Resid    float32 `json:"r"`            // the same after cancelling the best whole-frame shift
	Shift    float32 `json:"sh"`           // size of that shift, in 80ths of the frame width
	Hist     []byte  `json:"h"`            // 64-bin RGB histogram, each bin scaled to 0..255
	Faces    int     `json:"f,omitempty"`  // confident face detections
	FaceSize float32 `json:"fs,omitempty"` // largest face, as a fraction of frame height
	Kept     string  `json:"k,omitempty"`  // file name of the retained JPEG, if this frame was kept
}

// Video is the picture analysis of a clip.
type Video struct {
	Frames []Frame `json:"frames"`
	Source string  `json:"source"` // "original" or "proxy"
	Decode string  `json:"decode"` // "keyframes" or "full"
}

// Second is the feature record of one second of sound.
type Second struct {
	DB    float32 `json:"db"` // RMS level of the analysis mix, dBFS
	Flat  float32 `json:"fl"` // spectral flatness, 0 tonal .. 1 noise-like
	Cent  float32 `json:"c"`  // spectral centroid, Hz
	ZCR   float32 `json:"z"`  // zero crossings per sample
	Mod   float32 `json:"m"`  // share of envelope modulation in the 2.5–7 Hz syllable band (3 s window)
	Depth float32 `json:"dp"` // envelope modulation depth: std/mean of frame amplitude (3 s window)
	LowE  float32 `json:"le"` // share of frames under half the mean energy (3 s window)
	Beat  float32 `json:"b"`  // rhythmic regularity, 0..1 (8 s window)
	Bass  float32 `json:"bs"` // share of energy below 150 Hz
	Class string  `json:"cl"` // raw class of this second
}

// Audio is the sound analysis of a clip.
type Audio struct {
	Source   string            `json:"source"` // "original" or "proxy"
	Channels int               `json:"channels"`
	Seconds  []Second          `json:"seconds"`
	QC       []model.ChannelQC `json:"qc"`
}

// Result is everything analysis learns about one clip.
type Result struct {
	Version int    `json:"version"`
	Video   *Video `json:"video"`
	Audio   *Audio `json:"audio,omitempty"`
}

// ResultVersion changes whenever the meaning of the cached features changes.
const ResultVersion = 1
