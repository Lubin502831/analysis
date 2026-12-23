package background

import (
	"encoding/xml"
	"fmt"

	"github.com/google/uuid"
)

func NotificationID(info Info) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("background-task:"+info.ID+":"+info.Status)).String()
}

// NotificationText preserves literal task output as data inside escaped XML.
func NotificationText(info Info) (string, error) {
	summary := info.Summary
	if summary == "" {
		summary = fmt.Sprintf("%s: %s", info.Description, info.Status)
	}
	v := struct {
		XMLName    xml.Name `xml:"task-notification"`
		ID         string   `xml:"task-id"`
		ToolUseID  string   `xml:"tool-use-id,omitempty"`
		OutputFile string   `xml:"output-file"`
		Status     string   `xml:"status"`
		Summary    string   `xml:"summary"`
		Error      string   `xml:"error,omitempty"`
		Output     string   `xml:"output,omitempty"`
		Truncated  bool     `xml:"output-truncated"`
	}{ID: info.ID, ToolUseID: info.ToolUseID, OutputFile: info.OutputPath, Status: info.Status, Summary: summary, Error: info.Error, Output: bounded(info.Output, 8<<10), Truncated: info.Truncated || len(info.Output) > 8<<10}
	data, err := xml.Marshal(v)
	return string(data), err
}
