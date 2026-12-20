package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"shotindex/internal/analyze"
	"shotindex/internal/cache"
	"shotindex/internal/model"
	"shotindex/internal/segment"
	"shotindex/internal/vision"
)

// sample is one frame shown to the vision model.
type sample struct {
	t     float64
	frame string
	label *vision.Label
}

// labelAll shows frames of every clip to the vision model, re-divides each
// clip where the story beat changes, and writes the model's descriptions
// onto the segments. Answers are cached per frame.
func labelAll(ctx context.Context, vc *vision.Client, store *cache.Store, cfg *scanConfig, clips []*model.Clip, results []*analyze.Result) error {
	// Count the work first so progress can be reported.
	plans := make([][]sample, len(clips))
	total := 0
	for i, c := range clips {
		if results[i] == nil || results[i].Video == nil {
			continue
		}
		plans[i] = planSamples(c, results[i], cfg.visionInterval)
		total += len(plans[i])
	}
	logf("Describing %d frames with %s…", total, vc.Model())
	done, failures, asked := 0, 0, 0
	started := time.Now()
	for i, c := range clips {
		if len(plans[i]) == 0 {
			continue
		}
		vcache := store.LoadVision(c)
		var got []sample
		for _, s := range plans[i] {
			if ctx.Err() != nil {
				vcache.Save()
				return ctx.Err()
			}
			done++
			if l := vcache.Get(vc.Key(), s.frame); l != nil && !cfg.force {
				s.label = l
				got = append(got, s)
				continue
			}
			jpeg, err := os.ReadFile(filepath.Join(cfg.out, "frames", c.ID, s.frame))
			if err != nil {
				continue
			}
			asked++
			l, err := vc.Describe(ctx, jpeg, hintFor(c, s.t))
			if err != nil {
				failures++
				if cfg.verbose {
					logf("  %s @%.0fs: %v", c.RelPath, s.t, err)
				}
				// Give up early if the model never answers usefully.
				if failures >= 5 && failures == asked {
					vcache.Save()
					return fmt.Errorf("the first %d frames all failed; last error: %w", failures, err)
				}
				continue
			}
			vcache.Put(vc.Key(), s.frame, l)
			s.label = l
			got = append(got, s)
			if asked%10 == 0 {
				vcache.Save()
				rate := time.Since(started).Seconds() / float64(asked)
				logf("  %d/%d frames (%.1fs each)", done, total, rate)
			}
		}
		if err := vcache.Save(); err != nil {
			return err
		}
		applyLabels(c, results[i], cfg.seg, got)
	}
	if failures > 0 {
		logf("%d of %d frames could not be described and keep their signal-based labels.", failures, total)
	}
	return nil
}

// planSamples chooses the frames to describe: for every segment, one frame
// per vision interval and at least one, taken from the frames kept on disk.
func planSamples(c *model.Clip, r *analyze.Result, interval float64) []sample {
	var kept []analyze.Frame
	for _, f := range r.Video.Frames {
		if f.Kept != "" {
			kept = append(kept, f)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	if interval <= 0 {
		interval = 30
	}
	seen := map[string]bool{}
	var out []sample
	for _, s := range c.Segments {
		length := s.End - s.Start
		n := int(math.Max(1, math.Round(length/interval)))
		for k := 0; k < n; k++ {
			target := s.Start + (float64(k)+0.5)*length/float64(n)
			best, bestScore := -1, math.MaxFloat64
			for i, f := range kept {
				score := math.Abs(f.T - target)
				if f.T < s.Start || f.T >= s.End {
					score += 1000 // outside the segment: last resort
				}
				// Among near-equal candidates prefer the steadier frame.
				score += float64(f.Resid) / 40
				if score < bestScore {
					best, bestScore = i, score
				}
			}
			if best >= 0 && !seen[kept[best].Kept] {
				seen[kept[best].Kept] = true
				out = append(out, sample{t: kept[best].T, frame: kept[best].Kept})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].t < out[j].t })
	return out
}

// hintFor tells the model what the signal analysis already knows about the
// moment a frame comes from.
func hintFor(c *model.Clip, t float64) string {
	var parts []string
	for _, s := range c.Segments {
		if t >= s.Start && t < s.End {
			if s.Audio != "" && s.Audio != analyze.AudioNone {
				parts = append(parts, "sound at this moment is mostly "+s.Audio)
			}
			if s.Light != "" {
				parts = append(parts, "exposure reads "+s.Light)
			}
			break
		}
	}
	if !c.Created.IsZero() {
		parts = append(parts, "camera clock "+c.Created.Add(time.Duration(t*float64(time.Second))).Format("15:04"))
	}
	if c.SlowMotion {
		parts = append(parts, "recorded in slow motion")
	}
	return strings.Join(parts, "; ") + "."
}

// applyLabels rebuilds a clip's segments around the model's answers.
func applyLabels(c *model.Clip, r *analyze.Result, opt segment.Options, got []sample) {
	if len(got) == 0 {
		return
	}
	// A single answer that disagrees with matching neighbours on both sides
	// is more likely a misread frame than a three-way cut; follow the neighbours.
	beat := make([]string, len(got))
	for i, s := range got {
		beat[i] = s.label.Beat
	}
	for i := 1; i+1 < len(got); i++ {
		if beat[i-1] == beat[i+1] && beat[i] != beat[i-1] && got[i+1].t-got[i-1].t < 150 {
			beat[i] = beat[i-1]
		}
	}
	// Put a boundary wherever the beat changes: on an existing boundary
	// between the two frames if there is one, else halfway.
	var extra []float64
	for i := 1; i < len(got); i++ {
		if beat[i] == beat[i-1] {
			continue
		}
		a, b := got[i-1].t, got[i].t
		mid, at, found := (a+b)/2, 0.0, false
		for _, s := range c.Segments {
			if s.Start > a && s.Start < b && (!found || math.Abs(s.Start-mid) < math.Abs(at-mid)) {
				at, found = s.Start, true
			}
		}
		if !found {
			at = mid
		}
		extra = append(extra, at)
	}
	c.Segments = segment.Build(c, r, opt, extra)
	for _, s := range c.Segments {
		// Answers that fall inside the segment, or failing that the nearest one.
		var in []int
		for i, g := range got {
			if g.t >= s.Start && g.t < s.End {
				in = append(in, i)
			}
		}
		if len(in) == 0 {
			mid, best := (s.Start+s.End)/2, 0
			for i, g := range got {
				if math.Abs(g.t-mid) < math.Abs(got[best].t-mid) {
					best = i
				}
			}
			if math.Abs(got[best].t-mid) > math.Max(60, s.End-s.Start) {
				continue
			}
			in = []int{best}
		}
		votes := map[string]int{}
		for _, i := range in {
			votes[beat[i]]++
		}
		top := beat[in[len(in)/2]]
		for b, n := range votes {
			if n > votes[top] {
				top = b
			}
		}
		// Describe the segment with the agreeing answer nearest its middle.
		mid, rep := (s.Start+s.End)/2, -1
		for _, i := range in {
			if beat[i] != top {
				continue
			}
			if rep < 0 || math.Abs(got[i].t-mid) < math.Abs(got[rep].t-mid) {
				rep = i
			}
		}
		if rep < 0 {
			rep = in[len(in)/2]
		}
		l := got[rep].label
		s.Beat, s.Category = top, top
		s.Description = l.Description
		s.Keywords = l.Keywords
		if l.Scale != "" {
			s.Scale = l.Scale
		}
		if l.People != "" {
			s.People = l.People
		}
		s.Setting = l.Setting
		s.Thumb, s.ThumbTime = got[rep].frame, got[rep].t
		if top == "unusable" {
			s.Flags = append(s.Flags, "unusable")
		}
	}
}
