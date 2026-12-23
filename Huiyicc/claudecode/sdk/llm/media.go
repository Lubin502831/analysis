package llm

import (
	"encoding/base64"
	"strings"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// goai only serializes data URLs for image/document parts. Carry remote URLs
// through that conversion, then restore native URL sources before HTTP. The
// marker is a multiple of three bytes so its base64 prefix is unambiguous.
const urlMediaMarker = "__claude_url__:"

var encodedURLMediaMarker = base64.StdEncoding.EncodeToString([]byte(urlMediaMarker))

func mediaURLPlaceholder(kind, url string) string {
	mime := "image/png"
	if kind == message.BlockDocument {
		mime = "application/pdf"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString([]byte(urlMediaMarker+url))
}

func applyURLMedia(body map[string]any) {
	for _, msg := range objectSlice(body["messages"]) {
		for _, block := range objectSlice(msg["content"]) {
			if block["type"] != message.BlockImage && block["type"] != message.BlockDocument {
				continue
			}
			source, _ := block["source"].(map[string]any)
			data, _ := source["data"].(string)
			if !strings.HasPrefix(data, encodedURLMediaMarker) {
				continue
			}
			decoded, err := base64.StdEncoding.DecodeString(data)
			if err == nil && strings.HasPrefix(string(decoded), urlMediaMarker) {
				block["source"] = map[string]any{"type": "url", "url": strings.TrimPrefix(string(decoded), urlMediaMarker)}
			}
		}
	}
}
