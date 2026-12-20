// Package media finds clips on disk and reads their technical metadata.
package media

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Found is a clip file located by Discover.
type Found struct {
	Path  string // absolute path
	Root  string // the root it was found under
	Rel   string // path relative to Root
	Proxy string // camera proxy for the same clip, if one exists
}

var videoExt = map[string]bool{".mp4": true, ".mxf": true, ".mov": true, ".m4v": true}

// Sony card folders that never hold camera originals.
var skipDirs = map[string]bool{"THMBNL": true, "GENERAL": true, "TAKR": true, "UBIFS": true}

// Sony proxies are named <clip>S03.MP4 and live in a "Sub" folder beside the
// "Clip" folder (PRIVATE/M4ROOT/SUB on Alpha bodies, XDROOT/Sub on the FX6).
var proxyStem = regexp.MustCompile(`(?i)^(.+)S0\d$`)

// Discover walks the roots and returns every camera-original clip, sorted by
// path. Proxies are not returned as clips; when useProxies is set they are
// attached to the clip they belong to.
func Discover(roots []string, useProxies bool) ([]Found, error) {
	var found []Found
	proxies := map[string]string{} // key: parent dir + "\x00" + upper clip stem
	seen := map[string]bool{}
	for _, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(abs); err != nil {
			return nil, err
		}
		err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if path != abs && (strings.HasPrefix(name, ".") || skipDirs[strings.ToUpper(name)]) {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") || !videoExt[strings.ToLower(filepath.Ext(name))] {
				return nil
			}
			if seen[path] {
				return nil
			}
			seen[path] = true
			dir := filepath.Dir(path)
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			if strings.EqualFold(filepath.Base(dir), "SUB") {
				if m := proxyStem.FindStringSubmatch(stem); m != nil {
					proxies[filepath.Dir(dir)+"\x00"+strings.ToUpper(m[1])] = path
					return nil
				}
			}
			rel, _ := filepath.Rel(abs, path)
			found = append(found, Found{Path: path, Root: abs, Rel: rel})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if useProxies {
		for i := range found {
			dir := filepath.Dir(found[i].Path)
			if !strings.EqualFold(filepath.Base(dir), "CLIP") {
				continue
			}
			name := filepath.Base(found[i].Path)
			stem := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
			if p, ok := proxies[filepath.Dir(dir)+"\x00"+stem]; ok {
				found[i].Proxy = p
			}
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found, nil
}
