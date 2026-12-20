// Package segment divides a clip into stretches that each have one
// description. Camera originals rarely contain cuts, so the work is mostly
// finding where a continuous take changes character: the sound goes from
// music to speech, the camera is re-pointed at something else, or (when a
// vision model is in use) the story beat changes.
package segment

import (
	"math"
	"sort"

	"shotindex/internal/analyze"
	"shotindex/internal/classify"
	"shotindex/internal/model"
)

// Options controls segmentation.
type Options struct {
	MinLen float64 // shortest segment worth describing, seconds
	MaxLen float64 // longer segments are divided for navigation; 0 disables
}

// boundary priorities: a higher one wins when two fall close together.
const (
	prioVisual = 1
	prioAudio  = 2
	prioCut    = 3
	prioForced = 4
)

type boundary struct {
	t    float64
	prio int
}

// Timeline is the smoothed, per-second audio class track of a clip.
type Timeline struct {
	Class []string
}

// Smooth turns raw per-second classes into runs of at least minRun seconds.
func Smooth(secs []analyze.Second, minRun int) Timeline {
	n := len(secs)
	cls := make([]string, n)
	// Majority vote over a five-second window removes single-second flips.
	for i := range secs {
		counts := map[string]int{}
		best, bestN := secs[i].Class, 0
		for j := max(0, i-2); j <= min(n-1, i+2); j++ {
			c := secs[j].Class
			counts[c]++
			if counts[c] > bestN || (counts[c] == bestN && c == secs[i].Class) {
				best, bestN = c, counts[c]
			}
		}
		cls[i] = best
	}
	// Absorb runs shorter than minRun into the longer neighbouring run.
	for pass := 0; pass < 4; pass++ {
		changed := false
		for i := 0; i < n; {
			j := i
			for j < n && cls[j] == cls[i] {
				j++
			}
			if j-i < minRun && (i > 0 || j < n) {
				left, right := 0, 0
				for k := i - 1; k >= 0 && cls[k] == cls[i-1]; k-- {
					left++
				}
				for k := j; k < n && cls[k] == cls[j]; k++ {
					right++
				}
				repl := ""
				switch {
				case i == 0:
					repl = cls[j]
				case j == n:
					repl = cls[i-1]
				case left >= right:
					repl = cls[i-1]
				default:
					repl = cls[j]
				}
				for k := i; k < j; k++ {
					cls[k] = repl
				}
				changed = true
			}
			i = j
		}
		if !changed {
			break
		}
	}
	return Timeline{Class: cls}
}

// histDistance is 1 minus the Bhattacharyya coefficient of two histograms
// stored as scaled square roots: 0 for identical, 1 for disjoint.
func histDistance(a, b []float64) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return 1 - dot/math.Sqrt(na*nb)
}

func histOf(f analyze.Frame) []float64 {
	h := make([]float64, len(f.Hist))
	for i, b := range f.Hist {
		h[i] = float64(b)
	}
	return h
}

// visualBoundaries finds hard cuts and sustained changes of scene.
func visualBoundaries(frames []analyze.Frame) (cuts, changes []float64) {
	n := len(frames)
	if n < 4 {
		return
	}
	hists := make([][]float64, n)
	for i, f := range frames {
		hists[i] = histOf(f)
	}
	// Cuts: a residual far above its neighbourhood together with a jump in colour.
	for i := 1; i < n; i++ {
		r := float64(frames[i].Resid)
		if r < 22 {
			continue
		}
		var near []float64
		for j := max(1, i-6); j <= min(n-1, i+6); j++ {
			if j != i {
				near = append(near, float64(frames[j].Resid))
			}
		}
		sort.Float64s(near)
		med := near[len(near)/2]
		if r > 4*med+6 && histDistance(hists[i-1], hists[i]) > 0.12 {
			cuts = append(cuts, (frames[i-1].T+frames[i].T)/2)
		}
	}
	// Scene changes: the picture stays unlike the recent past for a while.
	const (
		window  = 24 // samples of history forming the reference
		sustain = 4  // samples that must all differ
		thresh  = 0.22
	)
	start := 0
	for i := sustain; i < n; i++ {
		if i-start < sustain*2 {
			continue
		}
		ref := make([]float64, len(hists[0]))
		a := max(start, i-sustain-window)
		for j := a; j <= i-sustain; j++ {
			for k, v := range hists[j] {
				ref[k] += v
			}
		}
		all := true
		for j := i - sustain + 1; j <= i; j++ {
			if histDistance(ref, hists[j]) < thresh {
				all = false
				break
			}
		}
		if all {
			at := i - sustain + 1
			changes = append(changes, (frames[at-1].T+frames[at].T)/2)
			start = at
		}
	}
	return
}

// Build divides the clip into segments and fills in every signal-based
// field. extra holds additional boundaries (from a vision model) that take
// precedence over the ones found here.
func Build(c *model.Clip, r *analyze.Result, opt Options, extra []float64) []*model.Segment {
	dur := c.Duration
	if r.Video != nil && len(r.Video.Frames) > 0 {
		if last := r.Video.Frames[len(r.Video.Frames)-1].T; last > dur {
			dur = last
		}
	}
	if dur <= 0 {
		return nil
	}
	minLen := opt.MinLen
	if minLen <= 0 {
		minLen = 8
	}
	var bs []boundary
	for _, t := range extra {
		bs = append(bs, boundary{t, prioForced})
	}
	var frames []analyze.Frame
	if r.Video != nil {
		frames = r.Video.Frames
		cuts, changes := visualBoundaries(frames)
		for _, t := range cuts {
			bs = append(bs, boundary{t, prioCut})
		}
		for _, t := range changes {
			bs = append(bs, boundary{t, prioVisual})
		}
	}
	var tl Timeline
	var secs []analyze.Second
	if r.Audio != nil {
		secs = r.Audio.Seconds
		tl = Smooth(secs, 4)
		for i := 1; i < len(tl.Class); i++ {
			if tl.Class[i] != tl.Class[i-1] {
				bs = append(bs, boundary{float64(i), prioAudio})
			}
		}
	}

	// Accept boundaries from the highest priority down, refusing any that
	// would leave a segment shorter than minLen. Cuts may sit closer.
	sort.SliceStable(bs, func(i, j int) bool {
		if bs[i].prio != bs[j].prio {
			return bs[i].prio > bs[j].prio
		}
		return bs[i].t < bs[j].t
	})
	accepted := []float64{0, dur}
	for _, b := range bs {
		gap := minLen
		if b.prio >= prioCut {
			gap = math.Min(minLen, 2)
		}
		ok := b.t > 0 && b.t < dur
		for _, a := range accepted {
			if math.Abs(a-b.t) < gap {
				ok = false
				break
			}
		}
		if ok {
			accepted = append(accepted, b.t)
		}
	}
	sort.Float64s(accepted)

	// Divide over-long segments at the quietest moment near each even split.
	if opt.MaxLen > 0 {
		var withSplits []float64
		for i := 0; i+1 < len(accepted); i++ {
			a, b := accepted[i], accepted[i+1]
			withSplits = append(withSplits, a)
			if b-a <= opt.MaxLen*1.25 {
				continue
			}
			parts := int(math.Ceil((b - a) / opt.MaxLen))
			for k := 1; k < parts; k++ {
				ideal := a + (b-a)*float64(k)/float64(parts)
				withSplits = append(withSplits, quietest(secs, ideal, (b-a)/float64(parts)*0.15))
			}
		}
		accepted = append(withSplits, dur)
	}

	clock := c.Clock()
	var segs []*model.Segment
	for i := 0; i+1 < len(accepted); i++ {
		s := &model.Segment{Index: i + 1, Start: accepted[i], End: accepted[i+1]}
		s.StartTC = clock.At(s.Start).String()
		if i+2 == len(accepted) {
			s.EndTC = c.EndTC
		} else {
			s.EndTC = clock.At(s.End).String()
		}
		describe(c, s, frames, secs, tl)
		segs = append(segs, s)
	}
	return segs
}

// quietest returns the centre of the quietest second within ±radius of t.
func quietest(secs []analyze.Second, t, radius float64) float64 {
	if len(secs) == 0 || radius < 1 {
		return t
	}
	best, bestDB := t, float32(math.MaxFloat32)
	for i := int(t - radius); i <= int(t+radius); i++ {
		if i < 0 || i >= len(secs) {
			continue
		}
		if secs[i].DB < bestDB {
			best, bestDB = float64(i)+0.5, secs[i].DB
		}
	}
	return best
}

func median32(v []float32) float32 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float32(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// describe fills in the signal-based fields of one segment.
func describe(c *model.Clip, s *model.Segment, frames []analyze.Frame, secs []analyze.Second, tl Timeline) {
	// Sound.
	switch {
	case c.AudioStreams == 0 || len(secs) == 0:
		s.Audio = analyze.AudioNone
	default:
		a, b := int(math.Floor(s.Start)), int(math.Ceil(s.End))
		if b > len(secs) {
			b = len(secs)
		}
		if a >= b {
			a = max(0, b-1)
		}
		smooth := map[string]int{}
		raw := map[string]float64{}
		for i := a; i < b; i++ {
			smooth[tl.Class[i]]++
			raw[secs[i].Class]++
		}
		best, bestN := analyze.AudioSilent, 0
		for _, cl := range analyze.AudioClasses {
			if smooth[cl] > bestN {
				best, bestN = cl, smooth[cl]
			}
		}
		s.Audio = best
		s.AudioMix = map[string]float64{}
		for cl, n := range raw {
			s.AudioMix[cl] = math.Round(100*n/float64(b-a)) / 100
		}
	}

	// Picture.
	var in []analyze.Frame
	for _, f := range frames {
		if f.T >= s.Start && f.T < s.End {
			in = append(in, f)
		}
	}
	if len(in) == 0 && len(frames) > 0 {
		// A segment shorter than the sample interval: take the nearest sample.
		mid := (s.Start + s.End) / 2
		best := 0
		for i, f := range frames {
			if math.Abs(f.T-mid) < math.Abs(frames[best].T-mid) {
				best = i
			}
		}
		in = []analyze.Frame{frames[best]}
	}
	if len(in) > 0 {
		var luma, hi, diff, resid, shift []float32
		var faceCounts []float32
		var faceSizes []float32
		withFaces := 0
		for i, f := range in {
			luma = append(luma, f.Luma)
			hi = append(hi, f.Hi)
			if i > 0 || f.T > s.Start+0.01 {
				diff = append(diff, f.Diff)
				resid = append(resid, f.Resid)
				shift = append(shift, f.Shift)
			}
			faceCounts = append(faceCounts, float32(f.Faces))
			if f.Faces > 0 {
				withFaces++
				faceSizes = append(faceSizes, f.FaceSize)
			}
		}
		l, h := median32(luma), median32(hi)
		switch {
		case l < 0.07:
			s.Light = classify.LightDark
		case l < 0.20:
			s.Light = classify.LightLow
		case l < 0.55:
			s.Light = classify.LightNormal
		default:
			s.Light = classify.LightBright
		}
		if h < 0.08 {
			s.Flags = append(s.Flags, "black")
		}
		d, rs, sh := median32(diff), median32(resid), median32(shift)
		switch {
		case len(diff) == 0:
			s.Motion = classify.MotionStatic
		case rs >= 14:
			s.Motion = classify.MotionActive
		case d < 2.2:
			s.Motion = classify.MotionStatic
		case sh >= 1 && rs < 0.7*d:
			s.Motion = classify.MotionCamera
		default:
			s.Motion = classify.MotionSubject
		}
		// Faces count only when they are seen in a fair share of samples;
		// a one-off detection is more likely a pattern in the decor.
		if float64(withFaces) >= 0.3*float64(len(in)) {
			sort.Slice(faceCounts, func(i, j int) bool { return faceCounts[i] < faceCounts[j] })
			s.Faces = int(faceCounts[int(0.7*float64(len(faceCounts)-1))])
			if s.Faces < 1 {
				s.Faces = 1
			}
			s.FaceSize = float64(math.Round(float64(median32(faceSizes))*100) / 100)
			switch {
			case s.FaceSize >= 0.30:
				s.Scale = classify.ScaleClose
			case s.FaceSize >= 0.13:
				s.Scale = classify.ScaleMedium
			default:
				s.Scale = classify.ScaleWide
			}
			switch {
			case s.Faces == 1:
				s.People = classify.PeopleOne
			case s.Faces == 2:
				s.People = classify.PeopleTwo
			default:
				s.People = classify.PeopleGroup
			}
		}
	}

	// Representative frame: a kept frame near the middle, steady, with faces if any.
	mid, length := (s.Start+s.End)/2, math.Max(s.End-s.Start, 1)
	bestScore := math.MaxFloat64
	for _, f := range frames {
		if f.Kept == "" {
			continue
		}
		score := math.Abs(f.T-mid)/length + float64(f.Resid)/60
		if f.T < s.Start || f.T >= s.End {
			score += 2 + math.Min(math.Abs(f.T-s.Start), math.Abs(f.T-s.End))
		}
		if f.Faces > 0 {
			score -= 0.15
		}
		if f.Luma < 0.03 {
			score += 0.5
		}
		if score < bestScore {
			bestScore = score
			s.Thumb, s.ThumbTime = f.Kept, f.T
		}
	}

	// Kind.
	switch {
	case hasFlag(s, "black") || c.Duration < 1.5:
		s.Kind = classify.KindNonContent
	case c.SlowMotion:
		s.Kind = classify.KindSlowMotion
	case s.Audio == analyze.AudioSpeech || s.Audio == analyze.AudioMixed:
		s.Kind = classify.KindSpeech
	case s.Audio == analyze.AudioMusic:
		s.Kind = classify.KindMusic
	case s.Audio == analyze.AudioCrowd:
		s.Kind = classify.KindCrowd
	default:
		s.Kind = classify.KindBRoll
	}
	if s.Kind == classify.KindMusic && s.Motion == classify.MotionActive && (s.Light == classify.LightLow || s.Light == classify.LightDark) {
		s.Flags = append(s.Flags, "possible dance floor")
	}
	if c.HighRate && !c.SlowMotion {
		s.Flags = append(s.Flags, "high frame rate")
	}
	s.Category = s.Kind
}

func hasFlag(s *model.Segment, f string) bool {
	for _, x := range s.Flags {
		if x == f {
			return true
		}
	}
	return false
}
