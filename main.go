// Command shotindex scans folders of camera-original video, works out what
// kind of shot each stretch of each clip is, and writes indexes that Avid
// Media Composer can import and that a person can browse.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"
)

const version = "0.1.0"

const usage = `shotindex ` + version + ` — index wedding footage for editing in Avid Media Composer

Usage:
  shotindex scan   [flags] FOLDER...   analyse footage and write the index
  shotindex export [flags]             rewrite the Avid files from an existing index
  shotindex debug  [flags] FILE        print the raw measurements for one clip
  shotindex doctor [flags]             check ffmpeg and, if named, the vision model
  shotindex beats                      print the built-in story beats
  shotindex version

Run "shotindex scan -h" for the flags of a command.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "scan":
		err = cmdScan(ctx, os.Args[2:])
	case "export":
		err = cmdExport(os.Args[2:])
	case "debug":
		err = cmdDebug(ctx, os.Args[2:])
	case "doctor":
		err = cmdDoctor(ctx, os.Args[2:])
	case "beats":
		err = cmdBeats()
	case "version", "-v", "--version":
		fmt.Println("shotindex", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "\ninterrupted; finished clips are cached and the next scan resumes from there")
			os.Exit(130)
		}
		fmt.Fprintln(os.Stderr, "shotindex:", err)
		os.Exit(1)
	}
}

// parseArgs parses flags that may appear before, between or after the
// positional arguments, and returns the positionals.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// multiFlag collects a repeatable key=value flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func (m multiFlag) pairs() (map[string]string, error) {
	out := map[string]string{}
	for _, v := range m {
		k, val, ok := strings.Cut(v, "=")
		if !ok || k == "" || val == "" {
			return nil, fmt.Errorf("expected KEY=VALUE, got %q", v)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(val)
	}
	return out, nil
}

func fmtDur(sec float64) string {
	d := time.Duration(sec * float64(time.Second)).Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, m, s)
	}
	return fmt.Sprintf("%dm%02ds", m, s)
}
