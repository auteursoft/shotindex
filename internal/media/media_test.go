package media

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, root string, parts ...string) string {
	t.Helper()
	p := filepath.Join(append([]string{root}, parts...)...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	alpha := touch(t, root, "A7RV", "PRIVATE", "M4ROOT", "CLIP", "C0001.MP4")
	alphaProxy := touch(t, root, "A7RV", "PRIVATE", "M4ROOT", "SUB", "C0001S03.MP4")
	touch(t, root, "A7RV", "PRIVATE", "M4ROOT", "CLIP", "C0001M01.XML")
	touch(t, root, "A7RV", "PRIVATE", "M4ROOT", "CLIP", "._C0001.MP4") // macOS resource fork
	touch(t, root, "A7RV", "PRIVATE", "M4ROOT", "THMBNL", "C0001T01.MP4")
	fx := touch(t, root, "FX6", "XDROOT", "Clip", "A001C001_260613AB.MXF")
	fxProxy := touch(t, root, "FX6", "XDROOT", "Sub", "A001C001_260613ABS03.MP4")
	loose := touch(t, root, "loose", "C0009.mov")
	// A clip whose own name ends in S03 but which is not in a Sub folder is a clip.
	odd := touch(t, root, "loose", "PARTYS03.MP4")

	found, err := Discover([]string{root}, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range found {
		got[f.Path] = f.Proxy
	}
	if len(found) != 4 {
		t.Fatalf("found %d clips: %v", len(found), got)
	}
	if got[alpha] != alphaProxy || got[fx] != fxProxy {
		t.Errorf("proxies not attached: %v", got)
	}
	if p, ok := got[loose]; !ok || p != "" {
		t.Errorf("loose clip: %v", got)
	}
	if _, ok := got[odd]; !ok {
		t.Errorf("clip ending in S03 outside a Sub folder was dropped")
	}
	found, _ = Discover([]string{root}, false)
	for _, f := range found {
		if f.Proxy != "" {
			t.Errorf("proxy attached with proxies off: %v", f)
		}
	}
	if len(found) != 4 {
		t.Errorf("proxies must never be listed as clips; got %d", len(found))
	}
}

func TestParseEmbeddedTC(t *testing.T) {
	cases := []struct {
		in        string
		base, per int
		full      bool
		want      string
	}{
		{"14:05:10:00", 24, 1, false, "14:05:10:00"},
		{"15:31:00;02", 30, 2, false, "15:31:00;02"}, // 59.94p counted at 30, as cameras do
		{"15:31:00;04", 30, 2, true, "15:31:00;02"},  // the same instant counted at 60
		{"15:30:59;58", 30, 2, false, "15:30:59;29"}, // frame 58 can only be a 60-count
		{"10:00:00:47", 25, 2, false, "10:00:00:23"}, // 50p
		{"10:00:00:119", 30, 4, false, "10:00:00:29"},
	}
	for _, c := range cases {
		tc, err := parseEmbeddedTC(c.in, c.base, c.per, c.full)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if tc.String() != c.want {
			t.Errorf("%s (per %d, full %v): got %s want %s", c.in, c.per, c.full, tc, c.want)
		}
	}
}
