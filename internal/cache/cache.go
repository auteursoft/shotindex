// Package cache stores per-clip analysis and vision answers in the output
// directory, so an interrupted scan resumes and a second scan with
// different export or segmentation settings does not decode anything again.
package cache

import (
	"encoding/json"
	"os"
	"path/filepath"

	"shotindex/internal/analyze"
	"shotindex/internal/model"
	"shotindex/internal/vision"
)

// Store is a cache rooted in an output directory.
type Store struct {
	dir string
}

// Open creates the cache directories.
func Open(outDir string) (*Store, error) {
	s := &Store{dir: filepath.Join(outDir, "cache")}
	for _, d := range []string{"analysis", "vision"} {
		if err := os.MkdirAll(filepath.Join(s.dir, d), 0o755); err != nil {
			return nil, err
		}
	}
	return s, nil
}

type analysisEntry struct {
	Path    string          `json:"path"`
	Size    int64           `json:"size"`
	ModTime int64           `json:"mod_time"`
	Params  string          `json:"params"`
	Result  *analyze.Result `json:"result"`
}

// LoadAnalysis returns the cached analysis of a clip if the file and the
// analysis parameters are unchanged.
func (s *Store) LoadAnalysis(c *model.Clip, params string) *analyze.Result {
	data, err := os.ReadFile(filepath.Join(s.dir, "analysis", c.ID+".json"))
	if err != nil {
		return nil
	}
	var e analysisEntry
	if json.Unmarshal(data, &e) != nil || e.Result == nil {
		return nil
	}
	if e.Path != c.Path || e.Size != c.Size || e.ModTime != c.ModTime || e.Params != params || e.Result.Version != analyze.ResultVersion {
		return nil
	}
	return e.Result
}

// SaveAnalysis writes a clip's analysis.
func (s *Store) SaveAnalysis(c *model.Clip, params string, r *analyze.Result) error {
	return writeJSON(filepath.Join(s.dir, "analysis", c.ID+".json"),
		analysisEntry{Path: c.Path, Size: c.Size, ModTime: c.ModTime, Params: params, Result: r})
}

// Vision holds a clip's cached frame labels, keyed by model and frame.
type Vision struct {
	path    string
	Labels  map[string]*vision.Label `json:"labels"`
	changed bool
}

// LoadVision opens the label cache of a clip.
func (s *Store) LoadVision(c *model.Clip) *Vision {
	v := &Vision{path: filepath.Join(s.dir, "vision", c.ID+".json"), Labels: map[string]*vision.Label{}}
	if data, err := os.ReadFile(v.path); err == nil {
		json.Unmarshal(data, v)
		if v.Labels == nil {
			v.Labels = map[string]*vision.Label{}
		}
	}
	return v
}

// Get returns a cached label.
func (v *Vision) Get(modelKey, frame string) *vision.Label { return v.Labels[modelKey+"/"+frame] }

// Put stores a label.
func (v *Vision) Put(modelKey, frame string, l *vision.Label) {
	v.Labels[modelKey+"/"+frame] = l
	v.changed = true
}

// Save writes the cache if anything was added.
func (v *Vision) Save() error {
	if !v.changed {
		return nil
	}
	v.changed = false
	return writeJSON(v.path, v)
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
