package analyze

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os/exec"
	"sort"
	"strings"

	"shotindex/internal/ffx"
	"shotindex/internal/model"
)

const (
	inRate    = 48000
	anaRate   = 16000
	frameLen  = 512 // 32 ms at 16 kHz
	frameHop  = 256 // 16 ms
	framesSec = float64(anaRate) / frameHop
	maxChans  = 8
)

// Hum is measured at the mains frequency and its first two harmonics,
// against bins that sit between them.
var (
	hum50  = []float64{50, 100, 150}
	hum60  = []float64{60, 120, 180}
	humRef = []float64{40, 75, 85, 110, 135, 165}
)

type chanState struct {
	peak     int
	sumSq    float64
	n        int64
	run      int
	clipRuns int
	blockSq  float64 // energy of the current 100 ms block
	blockN   int
	blocks   []float64 // dB of each 100 ms block
	lp       float64   // one-pole low-pass state for rumble
	lpSq     float64
	g50      []goertzel
	g60      []goertzel
	gRef     []goertzel
	p50      float64
	p60      float64
	pRef     float64
	gN       int
}

// frameFeat is the per-frame (16 ms hop) feature record.
type frameFeat struct {
	amp   float64 // RMS amplitude
	flat  float64
	cent  float64
	zcr   float64
	onset float64 // positive spectral flux
	bass  float64
}

// AnalyzeAudio decodes every audio channel of src, measures each channel for
// faults, and classifies a mono mix second by second. streams and channels
// describe src's audio layout as ffprobe reported it.
func AnalyzeAudio(ctx context.Context, t *ffx.Tools, src string, streams, channels int) (*Audio, error) {
	if streams == 0 || channels == 0 {
		return nil, nil
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-i", src, "-vn", "-sn", "-dn"}
	if streams == 1 {
		args = append(args, "-map", "0:a:0")
	} else {
		// Sony MXF carries each channel as its own mono stream.
		if streams > maxChans {
			streams = maxChans
		}
		var fc strings.Builder
		for i := 0; i < streams; i++ {
			fmt.Fprintf(&fc, "[0:a:%d]", i)
		}
		fmt.Fprintf(&fc, "amerge=inputs=%d[a]", streams)
		args = append(args, "-filter_complex", fc.String(), "-map", "[a]")
	}
	if channels > maxChans {
		channels = maxChans
		args = append(args, "-ac", fmt.Sprint(maxChans))
	}
	args = append(args, "-ar", fmt.Sprint(inRate), "-f", "s16le", "-")
	cmd := exec.CommandContext(ctx, t.FFmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	chans := make([]*chanState, channels)
	for i := range chans {
		cs := &chanState{}
		for _, f := range hum50 {
			cs.g50 = append(cs.g50, newGoertzel(f, inRate))
		}
		for _, f := range hum60 {
			cs.g60 = append(cs.g60, newGoertzel(f, inRate))
		}
		for _, f := range humRef {
			cs.gRef = append(cs.gRef, newGoertzel(f, inRate))
		}
		chans[i] = cs
	}
	const lpAlpha = 2 * math.Pi * 80 / inRate // one-pole low-pass at about 80 Hz

	var (
		rd      = bufio.NewReaderSize(stdout, 1<<20)
		block   = make([]byte, channels*2*4800)
		dec     = newDecimator()
		ring    []float64 // the frame under analysis: the last frameLen samples
		acc     = make([]float64, 0, 8*frameLen)
		sinceFr int
		frames  []frameFeat
		prevMag []float64
		window  = hann(frameLen)
		spec    = make([]complex128, frameLen)
	)
	emit := func() {
		// ring holds the most recent frameLen samples, oldest first.
		var e float64
		zc := 0
		for i, v := range ring {
			e += v * v
			if i > 0 && (v >= 0) != (ring[i-1] >= 0) {
				zc++
			}
			spec[i] = complex(v*window[i], 0)
		}
		fft(spec)
		half := frameLen / 2
		mag := make([]float64, half)
		var sumP, sumFP, bassP, logSum float64
		lo, hi := 100*frameLen/anaRate, 7000*frameLen/anaRate
		nb := 0
		for k := 1; k < half; k++ {
			re, im := real(spec[k]), imag(spec[k])
			p := re*re + im*im
			mag[k] = math.Sqrt(p)
			f := float64(k) * anaRate / frameLen
			sumP += p
			sumFP += f * p
			if f < 150 {
				bassP += p
			}
			if k >= lo && k <= hi {
				logSum += math.Log(p + 1e-12)
				nb++
			}
		}
		ff := frameFeat{amp: math.Sqrt(e / frameLen), zcr: float64(zc) / frameLen}
		if sumP > 1e-9 {
			ff.cent = sumFP / sumP
			ff.bass = bassP / sumP
			var arith float64
			for k := lo; k <= hi; k++ {
				arith += mag[k] * mag[k]
			}
			arith /= float64(nb)
			if arith > 1e-12 {
				ff.flat = math.Exp(logSum/float64(nb)) / arith
			}
		}
		if prevMag != nil {
			// Onset strength: rise in log-compressed magnitude, summed over bins.
			var on float64
			for k := 1; k < half; k++ {
				d := math.Log1p(1000*mag[k]) - math.Log1p(1000*prevMag[k])
				if d > 0 {
					on += d
				}
			}
			ff.onset = on / float64(half)
		}
		prevMag = mag
		frames = append(frames, ff)
	}

	for {
		n, err := io.ReadFull(rd, block)
		n -= n % (channels * 2)
		for off := 0; off < n; off += channels * 2 {
			var mix float64
			for c, cs := range chans {
				s := int(int16(binary.LittleEndian.Uint16(block[off+c*2:])))
				a := s
				if a < 0 {
					a = -a
				}
				if a > cs.peak {
					cs.peak = a
				}
				if a >= 32760 {
					cs.run++
				} else {
					if cs.run >= 3 {
						cs.clipRuns++
					}
					cs.run = 0
				}
				x := float64(s) / 32768
				cs.sumSq += x * x
				cs.n++
				cs.blockSq += x * x
				cs.blockN++
				if cs.blockN == inRate/10 {
					cs.blocks = append(cs.blocks, db(cs.blockSq/float64(cs.blockN)))
					cs.blockSq, cs.blockN = 0, 0
				}
				cs.lp += lpAlpha * (x - cs.lp)
				cs.lpSq += cs.lp * cs.lp
				for i := range cs.g50 {
					cs.g50[i].push(x)
				}
				for i := range cs.g60 {
					cs.g60[i].push(x)
				}
				for i := range cs.gRef {
					cs.gRef[i].push(x)
				}
				cs.gN++
				if cs.gN == inRate { // one-second blocks give 1 Hz resolution
					for i := range cs.g50 {
						cs.p50 += cs.g50[i].power()
					}
					for i := range cs.g60 {
						cs.p60 += cs.g60[i].power()
					}
					for i := range cs.gRef {
						cs.pRef += cs.gRef[i].power()
					}
					cs.gN = 0
				}
				mix += x
			}
			mix /= float64(channels)
			if y, ok := dec.push(mix); ok {
				if len(acc) == cap(acc) {
					acc = acc[:copy(acc, acc[len(acc)-frameLen:])]
				}
				acc = append(acc, y)
				sinceFr++
				if len(acc) >= frameLen && sinceFr >= frameHop {
					sinceFr = 0
					ring = acc[len(acc)-frameLen:]
					emit()
				}
			}
		}
		if err != nil {
			break
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if chans[0].n == 0 {
		if waitErr != nil {
			return nil, fmt.Errorf("ffmpeg could not decode the sound: %v: %s", waitErr, ffx.TailLines(stderr.String(), 3))
		}
		return nil, nil
	}

	a := &Audio{Channels: channels}
	a.Seconds = secondFeatures(frames)
	classifySeconds(a.Seconds)
	var speech, music float64
	for _, s := range a.Seconds {
		switch s.Class {
		case AudioSpeech, AudioMixed:
			speech++
		case AudioMusic:
			music++
		}
	}
	if n := float64(len(a.Seconds)); n > 0 {
		speech, music = speech/n, music/n
	}
	live := 0
	for i, cs := range chans {
		q := cs.report(i+1, speech, music)
		if !q.Dead {
			live++
		}
		a.QC = append(a.QC, q)
	}
	if live == 0 {
		// A clip with no sound at all is not a channel fault.
		for i := range a.QC {
			a.QC[i].Notes = nil
		}
	}
	return a, nil
}

// report summarises one channel. speech and music are the shares of the
// clip classified as each; they decide which faults are worth reporting,
// because a kick drum is not wind and a song has no noise floor to hear.
func (cs *chanState) report(ch int, speech, music float64) model.ChannelQC {
	if cs.run >= 3 {
		cs.clipRuns++
	}
	q := model.ChannelQC{Channel: ch, ClipRuns: cs.clipRuns}
	q.PeakDB = round1(20 * math.Log10(math.Max(float64(cs.peak), 1)/32768))
	q.RMSDB = round1(db(cs.sumSq / float64(max64(cs.n, 1))))
	blocks := append([]float64(nil), cs.blocks...)
	sort.Float64s(blocks)
	q.FloorDB = round1(percentile(blocks, 0.03))
	if cs.sumSq > 0 {
		q.RumblePct = round1(100 * cs.lpSq / cs.sumSq)
	}
	if cs.pRef > 0 {
		ref := cs.pRef / float64(len(humRef))
		h50, h60 := cs.p50/float64(len(hum50)), cs.p60/float64(len(hum60))
		if h50 >= h60 {
			q.HumDB, q.HumHz = round1(db(h50/ref)), 50
		} else {
			q.HumDB, q.HumHz = round1(db(h60/ref)), 60
		}
	}
	q.Dead = q.RMSDB < -75
	switch {
	case q.Dead:
		q.Notes = append(q.Notes, "silent channel")
		q.HumHz, q.HumDB = 0, 0
	default:
		if q.ClipRuns > 0 {
			q.Notes = append(q.Notes, fmt.Sprintf("clipping (%d places): De-clip", q.ClipRuns))
		}
		if q.HumDB >= 15 {
			q.Notes = append(q.Notes, fmt.Sprintf("%d Hz hum: De-hum", q.HumHz))
		} else {
			q.HumHz = 0
		}
		if q.RumblePct >= 35 && music < 0.3 {
			q.Notes = append(q.Notes, "heavy low-frequency energy, possibly wind or handling: De-wind / De-rustle")
		}
		if speech >= 0.25 && q.FloorDB > -38 && q.HumHz == 0 {
			q.Notes = append(q.Notes, fmt.Sprintf("high noise floor (%.0f dBFS): Voice De-noise / Dialogue Isolate", q.FloorDB))
		}
		if speech >= 0.25 && q.RMSDB < -40 && q.PeakDB < -20 {
			q.Notes = append(q.Notes, "very low level")
		}
	}
	return q
}

func hann(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1))
	}
	return w
}

// secondFeatures aggregates frame features into one record per second.
// Rhythm and modulation need context, so they use windows centred on the
// second and wider than it.
func secondFeatures(frames []frameFeat) []Second {
	nsec := int(math.Ceil(float64(len(frames)) / framesSec))
	out := make([]Second, 0, nsec)
	span := func(centre, width float64) []frameFeat {
		a := int((centre - width/2) * framesSec)
		b := int((centre + width/2) * framesSec)
		if a < 0 {
			a = 0
		}
		if b > len(frames) {
			b = len(frames)
		}
		if a >= b {
			return nil
		}
		return frames[a:b]
	}
	for s := 0; s < nsec; s++ {
		centre := float64(s) + 0.5
		w1 := span(centre, 1)
		if len(w1) == 0 {
			continue
		}
		var e, flat, cent, zcr, bass, wsum float64
		for _, f := range w1 {
			p := f.amp * f.amp
			e += p
			// Weight spectral shape by energy so pauses do not dominate.
			flat += f.flat * p
			cent += f.cent * p
			bass += f.bass * p
			zcr += f.zcr
			wsum += p
		}
		sec := Second{DB: float32(db(e / float64(len(w1)))), ZCR: float32(zcr / float64(len(w1)))}
		if wsum > 0 {
			sec.Flat, sec.Cent, sec.Bass = float32(flat/wsum), float32(cent/wsum), float32(bass/wsum)
		}
		sec.Mod, sec.Depth, sec.LowE = envelopeStats(span(centre, 3))
		sec.Beat = float32(beatStrength(span(centre, 8)))
		out = append(out, sec)
	}
	return out
}

// envelopeStats describes how the loudness envelope moves over a few
// seconds: mod is the share of its variation that falls at syllable rate
// (2.5–7 Hz), depth is how deep the variation is, and lowE is the share of
// frames well under the mean, i.e. pauses.
func envelopeStats(w []frameFeat) (mod, depth, lowE float32) {
	n := len(w)
	if n < 32 {
		return
	}
	var mean, meanE float64
	for _, f := range w {
		mean += f.amp
		meanE += f.amp * f.amp
	}
	mean /= float64(n)
	meanE /= float64(n)
	if mean < 1e-7 {
		return
	}
	var variance float64
	low := 0
	for _, f := range w {
		d := f.amp - mean
		variance += d * d
		if f.amp*f.amp < 0.5*meanE {
			low++
		}
	}
	variance /= float64(n)
	depth = float32(math.Sqrt(variance) / mean)
	lowE = float32(low) / float32(n)
	// Envelope spectrum by direct DFT at 0.5 Hz steps from 0.5 to 20 Hz.
	var band, total float64
	for f := 0.5; f <= 20; f += 0.5 {
		var re, im float64
		for i, fr := range w {
			ph := 2 * math.Pi * f * float64(i) / framesSec
			re += (fr.amp - mean) * math.Cos(ph)
			im -= (fr.amp - mean) * math.Sin(ph)
		}
		p := re*re + im*im
		total += p
		if f >= 2.5 && f <= 7 {
			band += p
		}
	}
	if total > 0 {
		mod = float32(band / total)
	}
	return
}

// beatStrength is the height of the strongest autocorrelation peak of the
// onset envelope at a lag between 0.3 and 1.0 s (60–200 beats per minute),
// relative to lag zero. Music with a pulse scores high; speech does not.
func beatStrength(w []frameFeat) float64 {
	n := len(w)
	if n < 250 { // about four seconds
		return 0
	}
	x := make([]float64, n)
	var mean float64
	for i, f := range w {
		x[i] = f.onset
		mean += f.onset
	}
	mean /= float64(n)
	var r0 float64
	for i := range x {
		x[i] -= mean
		r0 += x[i] * x[i]
	}
	if r0 < 1e-9 {
		return 0
	}
	best := 0.0
	minLag, maxLag := int(math.Round(0.3*framesSec)), int(math.Round(1.0*framesSec))
	for lag := minLag; lag <= maxLag; lag++ {
		var r float64
		for i := 0; i+lag < n; i++ {
			r += x[i] * x[i+lag]
		}
		r /= r0 * float64(n-lag) / float64(n)
		if r > best {
			best = r
		}
	}
	if best > 1 {
		best = 1
	}
	return best
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
