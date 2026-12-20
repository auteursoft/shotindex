package vision

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalOnlyByDefault(t *testing.T) {
	for url, local := range map[string]bool{
		"http://127.0.0.1:11434/v1":    true,
		"http://localhost:1234/v1":     true,
		"http://[::1]:8080/v1":         true,
		"http://192.168.1.20:11434/v1": false,
		"https://api.example.com/v1":   false,
	} {
		got, err := IsLocal(url)
		if err != nil || got != local {
			t.Errorf("%s: local=%v err=%v", url, got, err)
		}
	}
	if _, err := New(Config{BaseURL: "https://api.example.com/v1", Model: "m"}); err == nil {
		t.Error("a remote server must be refused unless allowed")
	}
	if _, err := New(Config{BaseURL: "https://api.example.com/v1", Model: "m", AllowRemote: true}); err != nil {
		t.Errorf("allowed remote: %v", err)
	}
}

// fakeServer imitates an OpenAI-compatible server. It rejects json_schema
// the way older servers do, then answers with fenced, slightly off JSON the
// way small models do.
func fakeServer(t *testing.T, sawImage *bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"testvl:latest"}]}`)
		case "/v1/chat/completions":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if rf, ok := body["response_format"].(map[string]any); ok && rf["type"] == "json_schema" {
				http.Error(w, `{"error":{"message":"json_schema not supported"}}`, http.StatusBadRequest)
				return
			}
			msgs := body["messages"].([]any)
			parts := msgs[1].(map[string]any)["content"].([]any)
			u := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
			*sawImage = strings.HasPrefix(u, "data:image/jpeg;base64,")
			content := "<think>hmm</think>```json\n{\"beat\":\"First Dance\",\"scale\":\"Medium\",\"people\":\"two\",\"setting\":\"indoor\",\"description\":\"A couple  dancing\\nunder string lights\",\"keywords\":\"dance, couple, Lights\"}\n```"
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestDescribe(t *testing.T) {
	saw := false
	srv := fakeServer(t, &saw)
	defer srv.Close()
	c, err := New(Config{BaseURL: srv.URL + "/v1", Model: "testvl"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	l, err := c.Describe(context.Background(), []byte{0xff, 0xd8, 0xff, 0xd9}, "sound: music")
	if err != nil {
		t.Fatal(err)
	}
	if !saw {
		t.Error("image was not sent as a base64 data URL")
	}
	if l.Beat != "first-dance" || l.Scale != "medium" || l.People != "two" || l.Setting != "indoor" {
		t.Errorf("label: %+v", l)
	}
	if l.Description != "A couple dancing under string lights" {
		t.Errorf("description: %q", l.Description)
	}
	if strings.Join(l.Keywords, ",") != "dance,couple,lights" {
		t.Errorf("keywords: %v", l.Keywords)
	}
	if c.mode != 1 {
		t.Errorf("expected fallback to json_object, mode=%d", c.mode)
	}
	if c2, _ := New(Config{BaseURL: srv.URL + "/v1", Model: "absent"}); c2.Check(context.Background()) == nil {
		t.Error("a missing model should be reported")
	}
}

func TestPick(t *testing.T) {
	beats := []string{"ceremony", "first-dance", "other"}
	for in, want := range map[string]string{"Ceremony": "ceremony", "first dance": "first-dance", "first_dance": "first-dance", "reception": "other", "": "other"} {
		if got := pick(in, beats, "other"); got != want {
			t.Errorf("pick(%q) = %q, want %q", in, got, want)
		}
	}
}
