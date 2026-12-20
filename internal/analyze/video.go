package analyze

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"

	"shotindex/internal/ffx"
	"shotindex/internal/pigo"
)

var showinfoRE = regexp.MustCompile(`Parsed_showinfo.*\bn:\s*\d+.*pts_time:\s*(-?[0-9.]+)`)

// AnalyzeVideo decodes src at a reduced size and sample rate and returns one
// feature record per sample. lut, when non-nil, converts log-encoded pixel
// values to display-referred ones before anything is measured or saved.
// Retained frames are written to frameDir as JPEG.
func AnalyzeVideo(ctx context.Context, t *ffx.Tools, src string, duration float64, lut *[256]uint8, frameDir string, opt Options) (*Video, error) {
	if opt.FullDecode {
		return analyzeVideo(ctx, t, src, lut, frameDir, opt, false)
	}
	// Keyframe-only decoding relies on the short GOPs Sony cameras write
	// (and costs nothing on all-intra files, where every frame is a
	// keyframe). If it fails, or the file turns out to have sparse
	// keyframes, decode every frame instead.
	v, err := analyzeVideo(ctx, t, src, lut, frameDir, opt, true)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || (duration > 10 && float64(len(v.Frames)) < duration/(4*math.Max(opt.Step, 0.5))) {
		return analyzeVideo(ctx, t, src, lut, frameDir, opt, false)
	}
	return v, nil
}

func analyzeVideo(ctx context.Context, t *ffx.Tools, src string, lut *[256]uint8, frameDir string, opt Options, keyOnly bool) (*Video, error) {
	if err := os.MkdirAll(frameDir, 0o755); err != nil {
		return nil, err
	}
	// Clear frames from an earlier, different run of this clip.
	if old, _ := filepath.Glob(filepath.Join(frameDir, "f*.jpg")); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}
	step := opt.Step
	if step <= 0 {
		step = 0.5
	}
	vf := fmt.Sprintf("select='isnan(prev_selected_t)+gte(t-prev_selected_t,%.3f)',"+
		"scale=%d:%d:force_original_aspect_ratio=decrease:flags=fast_bilinear,"+
		"pad=%d:%d:(ow-iw)/2:(oh-ih)/2,format=rgb24,showinfo",
		step-0.001, FrameW, FrameH, FrameW, FrameH)
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "info", "-nostats"}
	if t.HWAccel != "" {
		args = append(args, "-hwaccel", t.HWAccel)
	}
	if keyOnly {
		args = append(args, "-skip_frame", "nokey")
	}
	args = append(args, "-i", src, "-map", "0:v:0", "-an", "-sn", "-dn",
		"-vf", vf, "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	cmd := exec.CommandContext(ctx, t.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	// Frame timestamps arrive on stderr from showinfo, in frame order.
	var (
		mu    sync.Mutex
		times []float64
		tail  bytes.Buffer
		wg    sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Bytes()
			if m := showinfoRE.FindSubmatch(line); m != nil {
				if f, err := strconv.ParseFloat(string(m[1]), 64); err == nil {
					mu.Lock()
					times = append(times, f)
					mu.Unlock()
				}
				continue
			}
			if tail.Len() > 8<<10 {
				tail.Reset()
			}
			tail.Write(line)
			tail.WriteByte('\n')
		}
	}()

	var faces *pigo.Detector
	if opt.Faces {
		faces, _ = pigo.New()
	}
	quality := opt.JPEGQuality
	if quality <= 0 {
		quality = 80
	}
	keepEvery := opt.KeepEvery
	if keepEvery <= 0 {
		keepEvery = 5
	}

	var (
		out      = &Video{Decode: "full"}
		buf      = make([]byte, FrameW*FrameH*3)
		gray     = make([]uint8, FrameW*FrameH)
		prevTiny []uint8
		lastKept = math.Inf(-1)
		rd       = bufio.NewReaderSize(stdout, 1<<20)
		rgba     = image.NewRGBA(image.Rect(0, 0, FrameW, FrameH))
	)
	if keyOnly {
		out.Decode = "keyframes"
	}
	for {
		if _, err := io.ReadFull(rd, buf); err != nil {
			break
		}
		if lut != nil {
			for i, b := range buf {
				buf[i] = lut[b]
			}
		}
		var fr Frame
		small := downsample4(buf)
		fr.Luma, fr.Lo, fr.Hi, fr.Sat, fr.Warm, fr.Hist = colourStats(small)
		tiny := tinyGray(small)
		if prevTiny != nil {
			fr.Diff, fr.Resid, fr.Shift = motion(prevTiny, tiny)
		}
		prevTiny = tiny
		if faces != nil {
			toGray(buf, gray)
			fr.Faces, fr.FaceSize = detectFaces(faces, gray)
		}
		// Real timestamps are attached after the loop, so the decision to
		// keep a frame uses the nominal sample spacing, and the file is
		// named by sample number.
		nominal := float64(len(out.Frames)) * step
		if nominal-lastKept >= keepEvery-1e-6 {
			lastKept = nominal
			for i, j := 0, 0; i < len(buf); i, j = i+3, j+4 {
				rgba.Pix[j], rgba.Pix[j+1], rgba.Pix[j+2], rgba.Pix[j+3] = buf[i], buf[i+1], buf[i+2], 0xff
			}
			var jb bytes.Buffer
			name := fmt.Sprintf("f%06d.jpg", len(out.Frames))
			if err := jpeg.Encode(&jb, rgba, &jpeg.Options{Quality: quality}); err == nil {
				if err := os.WriteFile(filepath.Join(frameDir, name), jb.Bytes(), 0o644); err == nil {
					fr.Kept = name
				}
			}
		}
		out.Frames = append(out.Frames, fr)
	}
	io.Copy(io.Discard, rd)
	wg.Wait()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(out.Frames) == 0 {
		if waitErr != nil {
			return nil, fmt.Errorf("ffmpeg could not decode the picture: %v: %s", waitErr, ffx.TailLines(tail.String(), 3))
		}
		return nil, fmt.Errorf("ffmpeg returned no frames: %s", ffx.TailLines(tail.String(), 3))
	}

	// Attach real timestamps. The first frame defines time zero so that
	// container start offsets do not shift the index.
	base := 0.0
	if len(times) > 0 {
		base = times[0]
	}
	for i := range out.Frames {
		if i < len(times) {
			out.Frames[i].T = times[i] - base
		} else {
			out.Frames[i].T = float64(i) * step
		}
	}
	return out, nil
}

// downsample4 box-filters a FrameW×FrameH RGB image down by four.
func downsample4(src []byte) []uint8 {
	dst := make([]uint8, smallW*smallH*3)
	for y := 0; y < smallH; y++ {
		for x := 0; x < smallW; x++ {
			var r, g, b int
			for dy := 0; dy < 4; dy++ {
				p := ((y*4+dy)*FrameW + x*4) * 3
				for dx := 0; dx < 4; dx++ {
					r += int(src[p])
					g += int(src[p+1])
					b += int(src[p+2])
					p += 3
				}
			}
			o := (y*smallW + x) * 3
			dst[o], dst[o+1], dst[o+2] = uint8(r>>4), uint8(g>>4), uint8(b>>4)
		}
	}
	return dst
}

// colourStats measures brightness, saturation, colour balance and a coarse
// colour histogram of a small RGB image.
func colourStats(small []uint8) (luma, lo, hi, sat, warm float32, hist []byte) {
	var lh [256]int
	var ch [64]int
	var sumY, sumS, sumR, sumB, sumAll float64
	n := len(small) / 3
	for i := 0; i < len(small); i += 3 {
		r, g, b := int(small[i]), int(small[i+1]), int(small[i+2])
		y := (2126*r + 7152*g + 722*b) / 10000
		lh[y]++
		sumY += float64(y)
		mx, mn := max(r, g, b), min(r, g, b)
		if mx > 0 {
			sumS += float64(mx-mn) / float64(mx)
		}
		sumR += float64(r)
		sumB += float64(b)
		sumAll += float64(r + g + b)
		ch[(r>>6)<<4|(g>>6)<<2|b>>6]++
	}
	luma = float32(sumY / float64(n) / 255)
	sat = float32(sumS / float64(n))
	if sumAll > 0 {
		warm = float32((sumR - sumB) / sumAll)
	}
	pct := func(p float64) float32 {
		target := int(p * float64(n))
		acc := 0
		for v, c := range lh {
			acc += c
			if acc > target {
				return float32(v) / 255
			}
		}
		return 1
	}
	lo, hi = pct(0.05), pct(0.95)
	hist = make([]byte, 64)
	for i, c := range ch {
		// Square-root scaling keeps small but meaningful bins visible.
		hist[i] = uint8(math.Min(255, math.Round(255*math.Sqrt(float64(c)/float64(n)))))
	}
	return
}

// tinyGray reduces the small RGB image to a tinyW×tinyH luma image.
func tinyGray(small []uint8) []uint8 {
	dst := make([]uint8, tinyW*tinyH)
	for y := 0; y < tinyH; y++ {
		for x := 0; x < tinyW; x++ {
			sum := 0
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					p := ((y*2+dy)*smallW + x*2 + dx) * 3
					sum += (2126*int(small[p]) + 7152*int(small[p+1]) + 722*int(small[p+2])) / 10000
				}
			}
			dst[y*tinyW+x] = uint8(sum / 4)
		}
	}
	return dst
}

// motion compares two tiny luma images. diff is the mean absolute difference
// as they are; resid is the smallest difference over all whole-frame shifts
// of up to maxShift pixels, and shift is the size of the winning shift. A
// camera move shows as resid well under diff; subject movement shows as
// resid close to diff.
func motion(a, b []uint8) (diff, resid, shift float32) {
	const maxShift = 6
	const margin = maxShift
	best, bestDX, bestDY := math.MaxInt, 0, 0
	zero := 0
	for dy := -maxShift; dy <= maxShift; dy++ {
		for dx := -maxShift; dx <= maxShift; dx++ {
			sum := 0
			for y := margin; y < tinyH-margin; y++ {
				ra := a[y*tinyW+margin : y*tinyW+tinyW-margin]
				rb := b[(y+dy)*tinyW+margin+dx : (y+dy)*tinyW+tinyW-margin+dx]
				for i, va := range ra {
					d := int(va) - int(rb[i])
					if d < 0 {
						d = -d
					}
					sum += d
				}
				if sum >= best {
					break
				}
			}
			if dx == 0 && dy == 0 {
				zero = sum
				// The inner loop may have stopped early; redo it in full.
				if sum >= best {
					zero = 0
					for y := margin; y < tinyH-margin; y++ {
						for x := margin; x < tinyW-margin; x++ {
							d := int(a[y*tinyW+x]) - int(b[y*tinyW+x])
							if d < 0 {
								d = -d
							}
							zero += d
						}
					}
				}
			}
			// Prefer the smaller shift on ties so a static scene reports zero.
			if sum < best || (sum == best && dx*dx+dy*dy < bestDX*bestDX+bestDY*bestDY) {
				best, bestDX, bestDY = sum, dx, dy
			}
		}
	}
	n := float32((tinyW - 2*margin) * (tinyH - 2*margin))
	return float32(zero) / n, float32(best) / n, float32(math.Hypot(float64(bestDX), float64(bestDY)))
}

func toGray(rgb []byte, gray []uint8) {
	for i, j := 0, 0; i < len(rgb); i, j = i+3, j+1 {
		gray[j] = uint8((2126*int(rgb[i]) + 7152*int(rgb[i+1]) + 722*int(rgb[i+2])) / 10000)
	}
}

// detectFaces returns the number of confident faces and the height of the
// largest as a fraction of the frame height.
func detectFaces(d *pigo.Detector, gray []uint8) (int, float32) {
	dets := pigo.Cluster(d.Run(pigo.Params{
		Pixels: gray, Rows: FrameH, Cols: FrameW,
		MinSize: 24, MaxSize: FrameH, ShiftFactor: 0.1, ScaleFactor: 1.1,
	}), 0.2)
	sort.Slice(dets, func(i, j int) bool { return dets[i].Q > dets[j].Q })
	var kept []pigo.Detection
	for _, det := range dets {
		if det.Q < faceQuality {
			break
		}
		// A weaker hit whose centre lies inside a stronger one (or the
		// reverse) is part of the same face: a nose-and-mouth "face" inside
		// a face, or a window spanning head and shoulders.
		nested := false
		for _, k := range kept {
			dr, dc := abs(det.Row-k.Row), abs(det.Col-k.Col)
			if (dr < k.Scale/2 && dc < k.Scale/2) || (dr < det.Scale/2 && dc < det.Scale/2) {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, det)
		}
	}
	largest := 0
	for _, k := range kept {
		if k.Scale > largest {
			largest = k.Scale
		}
	}
	return len(kept), float32(largest) / FrameH
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// faceQuality is the cluster score a detection needs to count. pigo's own
// examples use 5; a higher bar trades a few missed faces for far fewer
// false hits on foliage, fabric and decor.
const faceQuality = 8.0

// SLog3LUT maps 8-bit S-Log3 code values, as ffmpeg delivers them from a
// video-range file, to display-referred values, so that brightness readings,
// thumbnails and the frames sent to a vision model look like a graded
// picture rather than a flat grey one. It uses Sony's published S-Log3
// formula for the transfer curve and ignores the gamut difference.
func SLog3LUT() *[256]uint8 {
	var lut [256]uint8
	for i := range lut {
		// ffmpeg expands video range (64–940 at 10 bit) to 0–255.
		cv := float64(i)/255*876 + 64
		var lin float64
		if cv >= 171.2102946929 {
			lin = math.Pow(10, (cv-420)/261.5)*(0.18+0.01) - 0.01
		} else {
			lin = (cv - 95) * 0.01125 / (171.2102946929 - 95)
		}
		// Scene-linear 0.18 grey lands at 0.46 with a plain 2.2 gamma.
		// A gentle shoulder keeps highlights above diffuse white.
		if lin < 0 {
			lin = 0
		}
		lin = lin / (1 + lin*0.15)
		v := math.Pow(lin, 1/2.2)
		lut[i] = uint8(math.Round(255 * math.Min(1, v)))
	}
	return &lut
}
