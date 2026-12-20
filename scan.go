package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"shotindex/internal/analyze"
	"shotindex/internal/cache"
	"shotindex/internal/classify"
	"shotindex/internal/events"
	"shotindex/internal/export"
	"shotindex/internal/ffx"
	"shotindex/internal/media"
	"shotindex/internal/model"
	"shotindex/internal/segment"
	"shotindex/internal/vision"
)

type scanConfig struct {
	roots       []string
	out         string
	jobs        int
	limit       int
	force       bool
	verbose     bool
	useProxies  bool
	audioSource string
	ana         analyze.Options
	seg         segment.Options
	eventGap    time.Duration
	zone        *time.Location
	cameraMap   map[string]string
	clockOffset map[string]time.Duration
	exp         export.Options

	visionModel    string
	visionURL      string
	visionInterval float64
	visionRemote   bool
	visionTimeout  time.Duration
	beats          []classify.Beat
}

func addExportFlags(fs *flag.FlagSet, o *export.Options) {
	fs.StringVar(&o.AvidFormat, "avid-format", "1080", "ALE VIDEO_FORMAT heading; match your Avid project: 1080, 720, CUSTOM (UHD and other rasters), NTSC or PAL")
	fs.StringVar(&o.IDColumn, "avid-id-column", "Source File", `bin column Avid matches clips on: "Source File" for linked files, or "Tape"`)
	fs.StringVar(&o.IDValue, "avid-id-value", "file", "what that column holds in your bin: file (C0001.MP4), stem (C0001) or path")
	fs.BoolVar(&o.CRLF, "crlf", false, "write Avid text files with Windows line endings")
	fs.StringVar(&o.User, "marker-user", "shotindex", "user name written on markers")
}

func checkExportOptions(o export.Options) error {
	switch o.IDValue {
	case "file", "stem", "path":
	default:
		return fmt.Errorf("--avid-id-value must be file, stem or path")
	}
	if o.IDColumn != "Source File" && o.IDColumn != "Tape" {
		return fmt.Errorf(`--avid-id-column must be "Source File" or "Tape"`)
	}
	return nil
}

func cmdScan(ctx context.Context, args []string) error {
	var cfg scanConfig
	var cams, offsets multiFlag
	var tz, beatsFile string
	var noProxies, noFaces bool
	var hwaccel, ffmpegPath, ffprobePath string
	var eventGapMin float64

	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.StringVar(&cfg.out, "o", "shotindex-out", "output folder")
	fs.IntVar(&cfg.jobs, "j", max(1, runtime.NumCPU()/4), "clips analysed at once")
	fs.IntVar(&cfg.limit, "limit", 0, "analyse only the first N clips (for a trial run)")
	fs.BoolVar(&cfg.force, "force", false, "ignore cached analysis")
	fs.BoolVar(&cfg.verbose, "v", false, "print per-clip warnings as they occur")
	fs.BoolVar(&noProxies, "no-proxies", false, "decode the originals even when camera proxies exist")
	fs.StringVar(&cfg.audioSource, "audio-source", "auto", "auto: sound from the same file as the picture; original: always from the camera original, for exact per-channel audio checks")
	fs.Float64Var(&cfg.ana.Step, "step", 0.5, "seconds between analysed frames")
	fs.Float64Var(&cfg.ana.KeepEvery, "keep-every", 5, "seconds between frames kept as JPEG")
	fs.BoolVar(&cfg.ana.FullDecode, "full-decode", false, "decode every frame instead of keyframes only (slower; long-GOP files only)")
	fs.BoolVar(&noFaces, "no-faces", false, "skip the built-in face detector")
	fs.Float64Var(&cfg.seg.MinLen, "min-shot", 8, "shortest shot worth its own entry, seconds")
	fs.Float64Var(&cfg.seg.MaxLen, "max-shot", 180, "divide longer shots for navigation, seconds; 0 to disable")
	fs.Float64Var(&eventGapMin, "event-gap", 10, "minutes without any camera rolling that start a new event")
	fs.StringVar(&tz, "tz", "", "time zone for clips that only carry UTC times, e.g. America/Chicago (default: this computer's)")
	fs.Var(&cams, "camera", "label clips with no Sony device record: PATHPART=LABEL (repeatable)")
	fs.Var(&offsets, "clock-offset", `correct a camera's clock: "LABEL=+90s" (repeatable)`)
	fs.StringVar(&cfg.visionModel, "vision-model", "", "name of a vision model to describe frames, e.g. one served by Ollama; empty disables")
	fs.StringVar(&cfg.visionURL, "vision-url", vision.DefaultURL, "OpenAI-compatible endpoint of the vision server")
	fs.Float64Var(&cfg.visionInterval, "vision-interval", 30, "seconds between frames shown to the vision model within a long shot")
	fs.BoolVar(&cfg.visionRemote, "allow-remote-vision", false, "allow a vision server that is not on this computer (frames are sent to it)")
	fs.DurationVar(&cfg.visionTimeout, "vision-timeout", 3*time.Minute, "time allowed for one frame")
	fs.StringVar(&beatsFile, "beats", "", "file of story beats to use instead of the built-in list (see: shotindex beats)")
	fs.StringVar(&hwaccel, "hwaccel", "", "ffmpeg hardware decoding, e.g. auto or videotoolbox (default: software)")
	fs.StringVar(&ffmpegPath, "ffmpeg", "", "path to ffmpeg")
	fs.StringVar(&ffprobePath, "ffprobe", "", "path to ffprobe")
	addExportFlags(fs, &cfg.exp)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: shotindex scan [flags] FOLDER...")
		fs.PrintDefaults()
	}
	roots, err := parseArgs(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if len(roots) == 0 {
		return errors.New("scan needs at least one folder of footage")
	}
	cfg.roots = roots
	cfg.useProxies = !noProxies
	cfg.ana.Faces = !noFaces
	cfg.eventGap = time.Duration(eventGapMin * float64(time.Minute))
	if cfg.audioSource != "auto" && cfg.audioSource != "original" {
		return errors.New("--audio-source must be auto or original")
	}
	if err := checkExportOptions(cfg.exp); err != nil {
		return err
	}
	if cfg.cameraMap, err = cams.pairs(); err != nil {
		return fmt.Errorf("--camera: %w", err)
	}
	offs, err := offsets.pairs()
	if err != nil {
		return fmt.Errorf("--clock-offset: %w", err)
	}
	cfg.clockOffset = map[string]time.Duration{}
	for k, v := range offs {
		d, err := time.ParseDuration(strings.TrimPrefix(v, "+"))
		if err != nil {
			return fmt.Errorf("--clock-offset %s: %w", k, err)
		}
		cfg.clockOffset[k] = d
	}
	if tz != "" {
		if cfg.zone, err = time.LoadLocation(tz); err != nil {
			return fmt.Errorf("--tz: %w", err)
		}
	}
	if beatsFile != "" {
		if cfg.beats, err = readBeats(beatsFile); err != nil {
			return fmt.Errorf("--beats: %w", err)
		}
	}
	tools, err := ffx.Locate(ffmpegPath, ffprobePath)
	if err != nil {
		return err
	}
	tools.HWAccel = hwaccel
	if _, major, minor, err := tools.Version(ctx); err == nil && major > 0 && (major < 5 || (major == 5 && minor < 1)) {
		return fmt.Errorf("ffmpeg %d.%d is too old; 5.1 or newer is needed", major, minor)
	}
	return runScan(ctx, tools, &cfg)
}

func readBeats(path string) ([]classify.Beat, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var beats []classify.Beat
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, hint, _ := strings.Cut(line, ":")
		name = strings.ToLower(strings.Join(strings.Fields(name), "-"))
		if name != "" {
			beats = append(beats, classify.Beat{Name: name, Hint: strings.TrimSpace(hint)})
		}
	}
	if len(beats) < 2 {
		return nil, errors.New("need at least two beats, one per line, as NAME: description")
	}
	hasOther := false
	for _, b := range beats {
		if b.Name == "other" {
			hasOther = true
		}
	}
	if !hasOther {
		beats = append(beats, classify.Beat{Name: "other", Hint: "none of the above"})
	}
	return beats, sc.Err()
}

func cmdBeats() error {
	fmt.Println("# Story beats, one per line as NAME: description. Edit and pass with --beats FILE.")
	for _, b := range classify.DefaultBeats {
		fmt.Printf("%s: %s\n", b.Name, b.Hint)
	}
	return nil
}

func logf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func runScan(ctx context.Context, tools *ffx.Tools, cfg *scanConfig) error {
	started := time.Now()
	found, err := media.Discover(cfg.roots, cfg.useProxies)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return fmt.Errorf("no .mp4, .mxf or .mov clips under %s", strings.Join(cfg.roots, ", "))
	}
	if cfg.limit > 0 && len(found) > cfg.limit {
		found = found[:cfg.limit]
	}
	if err := os.MkdirAll(cfg.out, 0o755); err != nil {
		return err
	}
	store, err := cache.Open(cfg.out)
	if err != nil {
		return err
	}

	// Set up the vision model before the long part so that a wrong URL or
	// model name fails in the first second, not after an hour of decoding.
	var vc *vision.Client
	if cfg.visionModel != "" {
		vc, err = vision.New(vision.Config{
			BaseURL: cfg.visionURL, Model: cfg.visionModel, APIKey: os.Getenv("SHOTINDEX_VISION_API_KEY"),
			AllowRemote: cfg.visionRemote, Timeout: cfg.visionTimeout, Beats: cfg.beats,
		})
		if err != nil {
			return err
		}
		if err := vc.Check(ctx); err != nil {
			return err
		}
		if local, _ := vision.IsLocal(cfg.visionURL); !local {
			logf("NOTE: frames will be sent to %s, which is not this computer.", cfg.visionURL)
		}
	}

	// 1. Probe.
	logf("Found %s. Reading metadata…", count(len(found), "clip"))
	clips := make([]*model.Clip, len(found))
	parallel(ctx, len(found), 8, func(i int) {
		c, err := media.Probe(ctx, tools, found[i], media.ProbeOptions{CameraMap: cfg.cameraMap, ClockOffset: cfg.clockOffset, Zone: cfg.zone})
		if err != nil {
			if c == nil {
				c = &model.Clip{Path: found[i].Path, Name: filepath.Base(found[i].Path)}
			}
			c.Error = err.Error()
		}
		clips[i] = c
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	events.DisambiguateCameras(clips)
	var totalDur float64
	for _, c := range clips {
		totalDur += c.Duration
	}
	logf("%s of footage. Analysing picture and sound (%d at a time)…", fmtDur(totalDur), cfg.jobs)

	// 2. Signal analysis, cached per clip.
	results := make([]*analyze.Result, len(clips))
	var mu sync.Mutex
	done, cached := 0, 0
	parallel(ctx, len(clips), cfg.jobs, func(i int) {
		c := clips[i]
		if c.Error != "" {
			return
		}
		t0 := time.Now()
		r, hit, err := analyseClip(ctx, tools, store, cfg, c)
		mu.Lock()
		defer mu.Unlock()
		done++
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			c.Error = err.Error()
			logf("[%d/%d] %s: FAILED: %v", done, len(clips), c.RelPath, err)
		case hit:
			cached++
			results[i] = r
		default:
			results[i] = r
			logf("[%d/%d] %s  %s  %s  (%.1fs)", done, len(clips), c.RelPath, c.Camera, fmtDur(c.Duration), time.Since(t0).Seconds())
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if cached > 0 {
		logf("%s came from the cache.", count(cached, "clip"))
	}

	// 3. Segmentation, with optional vision labelling.
	for i, c := range clips {
		r := results[i]
		if r == nil {
			continue
		}
		if r.Audio != nil {
			c.AudioQC = r.Audio.QC
			if r.Audio.Source == "proxy" {
				c.Warnings = append(c.Warnings, "audio checks were made on the camera proxy's compressed audio; rerun with --audio-source original for exact figures")
			}
		}
		c.Segments = segment.Build(c, r, cfg.seg, nil)
	}
	visionUsed := ""
	if vc != nil {
		if err := labelAll(ctx, vc, store, cfg, clips, results); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			logf("WARNING: vision labelling stopped: %v", err)
			logf("         The index below uses the labels gathered so far plus signal-based ones.")
		}
		visionUsed = vc.Model()
	}
	for _, c := range clips {
		for _, s := range c.Segments {
			if s.Thumb != "" && !strings.Contains(s.Thumb, "/") {
				s.Thumb = "frames/" + c.ID + "/" + s.Thumb
			}
		}
	}

	// 4. Events and export.
	idx := &model.Index{Tool: "shotindex", Version: version, Generated: time.Now(), Roots: cfg.roots, Vision: visionUsed, Clips: clips}
	idx.Events = events.Group(clips, cfg.eventGap)
	sort.SliceStable(idx.Clips, func(i, j int) bool { return idx.Clips[i].Created.Before(idx.Clips[j].Created) })
	if err := writeAll(cfg.out, idx, cfg.exp); err != nil {
		return err
	}
	report(idx, cfg.out, time.Since(started), cfg.verbose)
	return nil
}

// parallel runs fn(0..n-1) on up to workers goroutines, stopping early when
// the context is cancelled.
func parallel(ctx context.Context, n, workers int, fn func(i int)) {
	if workers < 1 {
		workers = 1
	}
	var wg sync.WaitGroup
	ch := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range ch {
				if ctx.Err() == nil {
					fn(i)
				}
			}
		}()
	}
	for i := 0; i < n && ctx.Err() == nil; i++ {
		ch <- i
	}
	close(ch)
	wg.Wait()
}

// analyseClip returns the picture and sound analysis of one clip, from the
// cache when the file and settings are unchanged.
func analyseClip(ctx context.Context, tools *ffx.Tools, store *cache.Store, cfg *scanConfig, c *model.Clip) (*analyze.Result, bool, error) {
	frameDir := filepath.Join(cfg.out, "frames", c.ID)
	var lut *[256]uint8
	if c.LogGamma && strings.Contains(strings.ToLower(c.Gamma), "s-log") {
		lut = analyze.SLog3LUT()
	}
	params := fmt.Sprintf("step=%.3f keep=%.2f faces=%v full=%v proxy=%s audio=%s lut=%v",
		cfg.ana.Step, cfg.ana.KeepEvery, cfg.ana.Faces, cfg.ana.FullDecode, c.Proxy, cfg.audioSource, lut != nil)
	if !cfg.force {
		if r := store.LoadAnalysis(c, params); r != nil && framesPresent(frameDir, r) {
			return r, true, nil
		}
	}
	// Prefer the camera's own proxy: the same pictures at a fraction of the
	// decoding cost. Fall back to the original if the proxy does not match.
	src, source := c.Path, "original"
	aStreams, aChannels := c.AudioStreams, c.AudioChannels
	if c.Proxy != "" {
		if pr, err := tools.Probe(ctx, c.Proxy); err == nil {
			pd := 0.0
			fmt.Sscanf(pr.Format.Duration, "%g", &pd)
			if math.Abs(pd-c.Duration) <= math.Max(1.0, 0.02*c.Duration) {
				src, source = c.Proxy, "proxy"
				aStreams, aChannels = 0, 0
				for _, s := range pr.Streams {
					if s.CodecType == "audio" {
						aStreams++
						aChannels += s.Channels
					}
				}
			} else {
				c.Warnings = append(c.Warnings, fmt.Sprintf("proxy %s is %.1fs long, the clip %.1fs; analysed the original instead", filepath.Base(c.Proxy), pd, c.Duration))
			}
		}
	}
	if source == "original" {
		c.Proxy = ""
	}
	v, err := analyze.AnalyzeVideo(ctx, tools, src, c.Duration, lut, frameDir, cfg.ana)
	if err != nil {
		return nil, false, err
	}
	v.Source = source
	r := &analyze.Result{Version: analyze.ResultVersion, Video: v}
	asrc, asource := src, source
	if cfg.audioSource == "original" && source == "proxy" {
		asrc, asource = c.Path, "original"
		aStreams, aChannels = c.AudioStreams, c.AudioChannels
	}
	a, err := analyze.AnalyzeAudio(ctx, tools, asrc, aStreams, aChannels)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		c.Warnings = append(c.Warnings, "sound could not be analysed: "+err.Error())
	}
	if a != nil {
		a.Source = asource
		r.Audio = a
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err := store.SaveAnalysis(c, params, r); err != nil {
		return nil, false, err
	}
	return r, false, nil
}

func framesPresent(dir string, r *analyze.Result) bool {
	if r.Video == nil {
		return false
	}
	for _, f := range r.Video.Frames {
		if f.Kept != "" {
			_, err := os.Stat(filepath.Join(dir, f.Kept))
			return err == nil
		}
	}
	return false
}

func writeAll(out string, idx *model.Index, o export.Options) error {
	if err := export.WriteJSON(filepath.Join(out, "index.json"), idx); err != nil {
		return err
	}
	if err := export.WriteCSV(filepath.Join(out, "clips.csv"), filepath.Join(out, "shots.csv"), idx); err != nil {
		return err
	}
	avid := filepath.Join(out, "avid")
	// Remove Avid files from an earlier run so stale ones cannot be imported.
	os.RemoveAll(filepath.Join(avid, "markers"))
	if old, _ := filepath.Glob(filepath.Join(avid, "*.ale")); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}
	if _, err := export.WriteALEs(avid, idx, o); err != nil {
		return err
	}
	if _, err := export.WriteMarkers(filepath.Join(avid, "markers"), idx, o); err != nil {
		return err
	}
	return export.WriteHTML(filepath.Join(out, "index.html"), idx, o)
}

func report(idx *model.Index, out string, took time.Duration, verbose bool) {
	cats := map[string]float64{}
	shots, failed, warned := 0, 0, 0
	var total float64
	for _, c := range idx.Clips {
		if c.Error != "" {
			failed++
		}
		if len(c.Warnings) > 0 {
			warned++
			if verbose {
				for _, w := range c.Warnings {
					logf("  %s: %s", c.RelPath, w)
				}
			}
		}
		for _, s := range c.Segments {
			shots++
			cats[s.Category] += s.End - s.Start
			total += s.End - s.Start
		}
	}
	keys := make([]string, 0, len(cats))
	for k := range cats {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return cats[keys[i]] > cats[keys[j]] })
	logf("")
	logf("%s, %s, %s, %s indexed in %s.", count(len(idx.Clips), "clip"), count(shots, "shot"), count(len(idx.Events), "event"), fmtDur(total), took.Round(time.Second))
	for _, k := range keys {
		logf("  %-20s %s", k, fmtDur(cats[k]))
	}
	if failed > 0 {
		logf("%s could not be read; see the warnings column of clips.csv.", count(failed, "clip"))
	}
	if warned > 0 && !verbose {
		logf("%s with warnings; see clips.csv or rerun with -v.", count(warned, "clip"))
	}
	abs, _ := filepath.Abs(out)
	logf("")
	logf("Open   %s", filepath.Join(abs, "index.html"))
	logf("Avid   %s", filepath.Join(abs, "avid"))
}

func cmdExport(args []string) error {
	var o export.Options
	var out string
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.StringVar(&out, "o", "shotindex-out", "output folder of an earlier scan")
	addExportFlags(fs, &o)
	if _, err := parseArgs(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if err := checkExportOptions(o); err != nil {
		return err
	}
	idx, err := export.ReadJSON(filepath.Join(out, "index.json"))
	if err != nil {
		return fmt.Errorf("no index in %s (run scan first): %w", out, err)
	}
	if err := writeAll(out, idx, o); err != nil {
		return err
	}
	logf("Rewrote the Avid files, CSVs and index.html in %s", out)
	return nil
}
