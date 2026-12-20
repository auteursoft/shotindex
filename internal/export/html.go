package export

import (
	_ "embed"
	"encoding/json"
	"os"
	"strings"

	"shotindex/internal/model"
)

//go:embed page.html
var page string

// WriteHTML writes a single self-contained page that browses the index. It
// loads thumbnails from the frames directory beside it and nothing from the
// network.
func WriteHTML(path string, idx *model.Index, o Options) error {
	payload := struct {
		*model.Index
		Export map[string]any `json:"export"`
	}{idx, map[string]any{"avid_format": o.AvidFormat, "id_column": o.IDColumn, "id_value": o.IDValue, "crlf": o.CRLF}}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	// encoding/json escapes <, > and & inside strings, so the payload cannot
	// close the script element it is embedded in.
	return os.WriteFile(path, []byte(strings.Replace(page, "__DATA__", string(data), 1)), 0o644)
}
