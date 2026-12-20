// Package vision asks a vision-language model to describe single frames.
//
// It speaks the OpenAI-compatible chat completions protocol, which Ollama,
// LM Studio, llama.cpp's server and vLLM all serve locally. By default only
// a server on this machine is accepted, so frames of the footage never
// leave it; any other host has to be allowed explicitly.
package vision

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"shotindex/internal/classify"
)

// DefaultURL is where Ollama serves its OpenAI-compatible API.
const DefaultURL = "http://127.0.0.1:11434/v1"

// Config selects the server and model.
type Config struct {
	BaseURL     string
	Model       string
	APIKey      string
	AllowRemote bool
	Timeout     time.Duration
	Beats       []classify.Beat
}

// Label is the model's description of one frame.
type Label struct {
	Beat        string   `json:"beat"`
	Scale       string   `json:"scale"`
	People      string   `json:"people"`
	Setting     string   `json:"setting"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`
}

// Client talks to one model on one server.
type Client struct {
	cfg    Config
	http   *http.Client
	system string
	schema map[string]any
	mode   int // response_format in use: 0 json_schema, 1 json_object, 2 none
}

var (
	scales   = []string{classify.ScaleWide, classify.ScaleMedium, classify.ScaleClose, classify.ScaleDetail}
	peoples  = []string{classify.PeopleNone, classify.PeopleOne, classify.PeopleTwo, classify.PeopleGroup}
	settings = []string{"indoor", "outdoor"}
)

// IsLocal reports whether a base URL points at this machine.
func IsLocal(base string) (bool, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return false, fmt.Errorf("bad vision URL %q", base)
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true, nil
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback(), nil
}

// New validates the configuration and builds a client.
func New(cfg Config) (*Client, error) {
	if cfg.Model == "" {
		return nil, errors.New("no vision model named")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	local, err := IsLocal(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if !local && !cfg.AllowRemote {
		return nil, fmt.Errorf("vision server %s is not on this machine; frames of the footage would be sent to it. Pass --allow-remote-vision if that is what you want", cfg.BaseURL)
	}
	if len(cfg.Beats) == 0 {
		cfg.Beats = classify.DefaultBeats
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Minute
	}
	c := &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
	var sb strings.Builder
	sb.WriteString("You label single frames taken from raw, unedited wedding video for a film editor who needs to find shots quickly. ")
	sb.WriteString("Look at the frame and answer with one JSON object and nothing else.\n\n")
	sb.WriteString("\"beat\": the part of the wedding day the frame most likely belongs to. Use exactly one of:\n")
	for _, b := range cfg.Beats {
		fmt.Fprintf(&sb, "- %s: %s\n", b.Name, b.Hint)
	}
	sb.WriteString("\n\"scale\": wide (people small in a large scene), medium (waist up or small group), close (a face or head and shoulders fills the frame), detail (an object, no person featured).\n")
	sb.WriteString("\"people\": none, one, two, or group (three or more).\n")
	sb.WriteString("\"setting\": indoor or outdoor.\n")
	sb.WriteString("\"description\": at most 18 words saying what is visibly happening, concrete and literal. Do not guess names or relationships you cannot see.\n")
	sb.WriteString("\"keywords\": up to 6 lower-case search words for things visible in the frame.\n")
	sb.WriteString("If the frame does not show enough to tell, choose the closest beat or \"other\"; never invent detail.")
	c.system = sb.String()
	c.schema = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"beat":        map[string]any{"type": "string", "enum": classify.BeatNames(cfg.Beats)},
			"scale":       map[string]any{"type": "string", "enum": scales},
			"people":      map[string]any{"type": "string", "enum": peoples},
			"setting":     map[string]any{"type": "string", "enum": settings},
			"description": map[string]any{"type": "string"},
			"keywords":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required":             []string{"beat", "scale", "people", "setting", "description", "keywords"},
		"additionalProperties": false,
	}
	return c, nil
}

// Key identifies the model and prompt, for caching answers.
func (c *Client) Key() string {
	sum := sha1.Sum([]byte(c.cfg.BaseURL + "\x00" + c.cfg.Model + "\x00" + c.system))
	return hex.EncodeToString(sum[:])[:12]
}

// Model returns the model name.
func (c *Client) Model() string { return c.cfg.Model }

// Check confirms the server answers and, when it lists models, that the
// requested one is among them.
func (c *Client) Check(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/models", nil)
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("vision server %s is not reachable: %w", c.cfg.BaseURL, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vision server %s answered %s", c.cfg.BaseURL, resp.Status)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &list) != nil || len(list.Data) == 0 {
		return nil
	}
	var names []string
	for _, m := range list.Data {
		if m.ID == c.cfg.Model || strings.TrimSuffix(m.ID, ":latest") == c.cfg.Model {
			return nil
		}
		names = append(names, m.ID)
	}
	return fmt.Errorf("vision server has no model %q; it offers: %s", c.cfg.Model, strings.Join(names, ", "))
}

func (c *Client) auth(req *http.Request) {
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Describe labels one JPEG frame. hint carries what is already known about
// the moment (sound, light, time of day) to help the model choose a beat.
func (c *Client) Describe(ctx context.Context, jpeg []byte, hint string) (*Label, error) {
	text := "Label this frame."
	if hint != "" {
		text += " Context measured from the clip, which may help but can be wrong: " + hint
	}
	img := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpeg)
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		body := map[string]any{
			"model":       c.cfg.Model,
			"temperature": 0,
			"max_tokens":  400,
			"stream":      false,
			"messages": []any{
				map[string]any{"role": "system", "content": c.system},
				map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "text", "text": text},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}},
				}},
			},
		}
		switch c.mode {
		case 0:
			body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "frame_label", "strict": true, "schema": c.schema}}
		case 1:
			body["response_format"] = map[string]any{"type": "json_object"}
		}
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/chat/completions", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		c.auth(req)
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusBadRequest && c.mode < 2:
			// The server does not support this response_format; step down.
			c.mode++
			lastErr = fmt.Errorf("server rejected the request: %s", snippet(data))
			continue
		case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
			lastErr = fmt.Errorf("server answered %s: %s", resp.Status, snippet(data))
			time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
			continue
		case resp.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("server answered %s: %s", resp.Status, snippet(data))
		}
		var cr chatResponse
		if err := json.Unmarshal(data, &cr); err != nil || len(cr.Choices) == 0 {
			lastErr = fmt.Errorf("unexpected reply: %s", snippet(data))
			continue
		}
		l, err := c.parse(cr.Choices[0].Message.Content)
		if err != nil {
			lastErr = err
			continue
		}
		return l, nil
	}
	return nil, lastErr
}

var thinkRE = regexp.MustCompile(`(?s)<think>.*?</think>`)

// parse reads the model's JSON, tolerating code fences, reasoning blocks,
// keyword strings and labels that are close to but not exactly a listed one.
func (c *Client) parse(content string) (*Label, error) {
	content = thinkRE.ReplaceAllString(content, "")
	i, j := strings.Index(content, "{"), strings.LastIndex(content, "}")
	if i < 0 || j <= i {
		return nil, fmt.Errorf("model did not return JSON: %s", snippet([]byte(content)))
	}
	var loose map[string]any
	if err := json.Unmarshal([]byte(content[i:j+1]), &loose); err != nil {
		return nil, fmt.Errorf("model returned malformed JSON: %s", snippet([]byte(content)))
	}
	str := func(k string) string {
		s, _ := loose[k].(string)
		return strings.TrimSpace(s)
	}
	l := &Label{
		Beat:        pick(str("beat"), classify.BeatNames(c.cfg.Beats), "other"),
		Scale:       pick(str("scale"), scales, ""),
		People:      pick(str("people"), peoples, ""),
		Setting:     pick(str("setting"), settings, ""),
		Description: oneLine(str("description"), 160),
	}
	switch kw := loose["keywords"].(type) {
	case []any:
		for _, k := range kw {
			if s, ok := k.(string); ok {
				l.Keywords = append(l.Keywords, s)
			}
		}
	case string:
		l.Keywords = strings.FieldsFunc(kw, func(r rune) bool { return r == ',' || r == ';' })
	}
	var kws []string
	seen := map[string]bool{}
	for _, k := range l.Keywords {
		k = strings.ToLower(oneLine(k, 30))
		if k != "" && !seen[k] && len(kws) < 8 {
			seen[k] = true
			kws = append(kws, k)
		}
	}
	l.Keywords = kws
	return l, nil
}

// pick maps a model's wording onto one of the allowed values.
func pick(v string, allowed []string, fallback string) string {
	norm := func(s string) string {
		return strings.NewReplacer(" ", "-", "_", "-", "/", "-").Replace(strings.ToLower(strings.TrimSpace(s)))
	}
	n := norm(v)
	for _, a := range allowed {
		if norm(a) == n {
			return a
		}
	}
	for _, a := range allowed {
		if n != "" && (strings.HasPrefix(n, norm(a)) || strings.HasPrefix(norm(a), n)) {
			return a
		}
	}
	// Fall back to the last allowed value when it is the catch-all.
	if fallback != "" {
		for _, a := range allowed {
			if a == fallback {
				return a
			}
		}
		if len(allowed) > 0 {
			return allowed[len(allowed)-1]
		}
	}
	return ""
}

func oneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return s
}

func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 240 {
		s = s[:240] + "…"
	}
	return s
}
