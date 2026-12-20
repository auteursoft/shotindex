// Package pigo is a trimmed copy of the face detector from
// github.com/esimov/pigo (v1.4.6, MIT licence, see LICENSE in this
// directory), which implements "Object Detection with Pixel Intensity
// Comparisons Organized in Decision Trees" by Markuš et al.
//
// Only upright detection is kept. The code is copied rather than imported so
// that shotindex builds with the standard library alone: recent pigo
// releases pull a GUI toolkit and a WebRTC stack into the module graph.
// The cascade file "facefinder" is the one shipped with pigo.
package pigo

import (
	_ "embed"
	"encoding/binary"
	"errors"
	"math"
	"sort"
)

//go:embed facefinder
var facefinder []byte

// Detector is an unpacked cascade of decision trees.
type Detector struct {
	treeDepth     uint32
	treeNum       uint32
	leaves        int
	treeCodes     []int8
	treePred      []float32
	treeThreshold []float32
}

// Detection is a face candidate: the centre, the window size in pixels and
// a quality score (higher is more confident).
type Detection struct {
	Row, Col, Scale int
	Q               float32
}

// Params configures a detection run over an 8-bit grayscale image.
type Params struct {
	Pixels      []uint8
	Rows, Cols  int
	MinSize     int
	MaxSize     int
	ShiftFactor float64
	ScaleFactor float64
}

// New unpacks the embedded face cascade.
func New() (*Detector, error) { return unpack(facefinder) }

func unpack(packet []byte) (*Detector, error) {
	if len(packet) < 16 {
		return nil, errors.New("pigo: cascade too short")
	}
	pos := 8
	d := &Detector{}
	d.treeDepth = binary.LittleEndian.Uint32(packet[pos:])
	pos += 4
	d.treeNum = binary.LittleEndian.Uint32(packet[pos:])
	pos += 4
	if d.treeDepth == 0 || d.treeDepth > 16 {
		return nil, errors.New("pigo: bad cascade header")
	}
	d.leaves = 1 << d.treeDepth
	codeLen := 4*d.leaves - 4
	need := int(d.treeNum) * (codeLen + 4*d.leaves + 4)
	if len(packet)-pos < need {
		return nil, errors.New("pigo: cascade truncated")
	}
	d.treeThreshold = make([]float32, 0, d.treeNum)
	d.treeCodes = make([]int8, 0, int(d.treeNum)*4*d.leaves)
	d.treePred = make([]float32, 0, int(d.treeNum)*d.leaves)
	for t := 0; t < int(d.treeNum); t++ {
		d.treeCodes = append(d.treeCodes, 0, 0, 0, 0)
		for _, b := range packet[pos : pos+codeLen] {
			d.treeCodes = append(d.treeCodes, int8(b))
		}
		pos += codeLen
		for i := 0; i < d.leaves; i++ {
			d.treePred = append(d.treePred, math.Float32frombits(binary.LittleEndian.Uint32(packet[pos:])))
			pos += 4
		}
		d.treeThreshold = append(d.treeThreshold, math.Float32frombits(binary.LittleEndian.Uint32(packet[pos:])))
		pos += 4
	}
	return d, nil
}

func (d *Detector) classifyRegion(r, c, s int, pixels []uint8, dim int) float32 {
	var (
		root int
		out  float32
	)
	r *= 256
	c *= 256
	depth := int(d.treeDepth)
	for i := 0; i < int(d.treeNum); i++ {
		idx := 1
		for j := 0; j < depth; j++ {
			k := root + 4*idx
			x1 := ((r+int(d.treeCodes[k])*s)>>8)*dim + ((c + int(d.treeCodes[k+1])*s) >> 8)
			x2 := ((r+int(d.treeCodes[k+2])*s)>>8)*dim + ((c + int(d.treeCodes[k+3])*s) >> 8)
			if pixels[x1] <= pixels[x2] {
				idx = 2*idx + 1
			} else {
				idx = 2 * idx
			}
		}
		out += d.treePred[d.leaves*i+idx-d.leaves]
		if out <= d.treeThreshold[i] {
			return -1
		}
		root += 4 * d.leaves
	}
	return out - d.treeThreshold[d.treeNum-1]
}

// Run slides the detection window over the image at every scale and returns
// the raw, overlapping candidates.
func (d *Detector) Run(p Params) []Detection {
	var dets []Detection
	scale := p.MinSize
	for scale <= p.MaxSize {
		step := int(math.Max(p.ShiftFactor*float64(scale), 1))
		offset := scale/2 + 1
		for row := offset; row <= p.Rows-offset; row += step {
			for col := offset; col <= p.Cols-offset; col += step {
				if q := d.classifyRegion(row, col, scale, p.Pixels, p.Cols); q > 0 {
					dets = append(dets, Detection{row, col, scale, q})
				}
			}
		}
		scale = int(float64(scale) + math.Max(2, float64(scale)*p.ScaleFactor-float64(scale)))
	}
	return dets
}

// Cluster merges overlapping candidates. The score of a cluster is the sum
// of its members' scores, so it grows with the number of agreeing windows.
func Cluster(dets []Detection, iouThreshold float64) []Detection {
	sort.Slice(dets, func(i, j int) bool { return dets[i].Q < dets[j].Q })
	iou := func(a, b Detection) float64 {
		r1, c1, s1 := float64(a.Row), float64(a.Col), float64(a.Scale)
		r2, c2, s2 := float64(b.Row), float64(b.Col), float64(b.Scale)
		overRow := math.Max(0, math.Min(r1+s1/2, r2+s2/2)-math.Max(r1-s1/2, r2-s2/2))
		overCol := math.Max(0, math.Min(c1+s1/2, c2+s2/2)-math.Max(c1-s1/2, c2-s2/2))
		return overRow * overCol / (s1*s1 + s2*s2 - overRow*overCol)
	}
	assigned := make([]bool, len(dets))
	var clusters []Detection
	for i := range dets {
		if assigned[i] {
			continue
		}
		var r, c, s, n int
		var q float32
		for j := range dets {
			if iou(dets[i], dets[j]) > iouThreshold {
				assigned[j] = true
				r += dets[j].Row
				c += dets[j].Col
				s += dets[j].Scale
				q += dets[j].Q
				n++
			}
		}
		if n > 0 {
			clusters = append(clusters, Detection{r / n, c / n, s / n, q})
		}
	}
	return clusters
}
