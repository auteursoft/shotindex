package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"shotindex/internal/analyze"
	"shotindex/internal/classify"
	"shotindex/internal/ffx"
	"shotindex/internal/media"
	"shotindex/internal/segment"
	"shotindex/internal/vision"
)

// cmdDebug prints everything measured for one clip, as tab-separated text,
// so thresholds can be judged against footage whose content is known.
func cmdDebug(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("debug", flag.ContinueOnError)
	full := fs.Bool("full-decode", false, "decode every frame")
	noFaces := fs.Bool("no-faces", false, "skip the face detector")
	pos, err := parseArgs(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if len(pos) != 1 {
		return errors.New("debug needs exactly one file")
	}
	tools, err := ffx.Locate("", "")
	if err != nil {
		return err
	}
	abs, _ := filepath.Abs(pos[0])
	c, err := media.Probe(ctx, tools, media.Found{Path: abs, Root: filepath.Dir(abs), Rel: filepath.Base(abs)}, media.ProbeOptions{})
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "shotindex-debug-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var lut *[256]uint8
	if c.LogGamma && strings.Contains(strings.ToLower(c.Gamma), "s-log") {
		lut = analyze.SLog3LUT()
	}
	opt := analyze.Options{Step: 0.5, KeepEvery: 5, Faces: !*noFaces, FullDecode: *full}
	v, err := analyze.AnalyzeVideo(ctx, tools, abs, c.Duration, lut, tmp, opt)
	if err != nil {
		return err
	}
	a, err := analyze.AnalyzeAudio(ctx, tools, abs, c.AudioStreams, c.AudioChannels)
	if err != nil {
		return err
	}
	r := &analyze.Result{Version: analyze.ResultVersion, Video: v, Audio: a}
	fmt.Printf("# %s  %s  %s  %dx%d  %s fps  %s -> %s  camera %s  gamma %q  created %s (%s)  decode %s\n",
		c.SourceFile, c.Container, c.VideoCodec, c.Width, c.Height, c.FPS, c.StartTC, c.EndTC, c.Camera, c.Gamma,
		c.Created.Format("2006-01-02 15:04:05 -0700"), c.CreatedSource, v.Decode)
	for _, w := range c.Warnings {
		fmt.Println("# warning:", w)
	}
	fmt.Println("\n# picture: t\tluma\tlo\thi\tsat\twarm\tdiff\tresid\tshift\tfaces\tfacesize")
	for _, f := range v.Frames {
		fmt.Printf("%.2f\t%.3f\t%.3f\t%.3f\t%.3f\t%+.3f\t%.1f\t%.1f\t%.1f\t%d\t%.2f\n", f.T, f.Luma, f.Lo, f.Hi, f.Sat, f.Warm, f.Diff, f.Resid, f.Shift, f.Faces, f.FaceSize)
	}
	if a != nil {
		tl := segment.Smooth(a.Seconds, 4)
		fmt.Println("\n# sound: second\tdB\tflat\tcentroid\tmod\tdepth\tlowE\tbeat\tbass\traw\tsmoothed")
		for i, s := range a.Seconds {
			fmt.Printf("%d\t%.1f\t%.2f\t%.0f\t%.2f\t%.2f\t%.2f\t%.2f\t%.2f\t%s\t%s\n", i, s.DB, s.Flat, s.Cent, s.Mod, s.Depth, s.LowE, s.Beat, s.Bass, s.Class, tl.Class[i])
		}
		fmt.Println("\n# channels: ch\tpeak dB\trms dB\tfloor dB\tclip runs\thum dB\trumble %\tnotes")
		for _, q := range a.QC {
			fmt.Printf("%d\t%.1f\t%.1f\t%.1f\t%d\t%.1f\t%.1f\t%s\n", q.Channel, q.PeakDB, q.RMSDB, q.FloorDB, q.ClipRuns, q.HumDB, q.RumblePct, strings.Join(q.Notes, "; "))
		}
	}
	fmt.Println("\n# shots: #\tstart\tend\tin\tout\tkind\tsound\tmotion\tlight\tscale\tpeople\tflags")
	for _, s := range segment.Build(c, r, segment.Options{MinLen: 8, MaxLen: 180}, nil) {
		fmt.Printf("%d\t%.1f\t%.1f\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.Index, s.Start, s.End, s.StartTC, s.EndTC, s.Kind, s.Audio, s.Motion, s.Light, s.Scale, s.People, strings.Join(s.Flags, ","))
	}
	return nil
}

func cmdDoctor(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	model := fs.String("vision-model", "", "vision model to check")
	url := fs.String("vision-url", vision.DefaultURL, "vision server")
	remote := fs.Bool("allow-remote-vision", false, "allow a server that is not this computer")
	if _, err := parseArgs(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	tools, err := ffx.Locate("", "")
	if err != nil {
		return err
	}
	banner, major, minor, err := tools.Version(ctx)
	if err != nil {
		return err
	}
	fmt.Println("ffmpeg :", tools.FFmpeg)
	fmt.Println("        ", banner)
	fmt.Println("ffprobe:", tools.FFprobe)
	if major > 0 && (major < 5 || (major == 5 && minor < 1)) {
		return fmt.Errorf("ffmpeg %d.%d is too old; 5.1 or newer is needed", major, minor)
	}
	fmt.Println("ffmpeg is new enough.")
	if *model == "" {
		fmt.Println("vision : not checked (name a model with --vision-model to check it)")
		return nil
	}
	vc, err := vision.New(vision.Config{BaseURL: *url, Model: *model, APIKey: os.Getenv("SHOTINDEX_VISION_API_KEY"), AllowRemote: *remote, Beats: classify.DefaultBeats})
	if err != nil {
		return err
	}
	if err := vc.Check(ctx); err != nil {
		return err
	}
	fmt.Printf("vision : %s answers at %s\n", *model, *url)
	return nil
}
