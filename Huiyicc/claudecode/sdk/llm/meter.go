package llm

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"github.com/Huiyicc/claudecode/sdk/message"
)

// goai's normalized chunks omit search charges, cache TTLs and usage seen
// before a stream error. Observe the original SSE bytes without changing
// them or buffering the response. One meter belongs to one HTTP attempt.
const maxMeterEventBytes = 1 << 20

type requestMeterKey struct{}

type requestMeter struct {
	mu                                   sync.Mutex
	model                                string
	usage                                map[string]json.RawMessage
	started, stopped, invalid, finalized bool
	finalOutput                          bool
	line, data                           []byte
	skipLine, skipEvent                  bool
	skipLF                               bool
	responseErr                          error
}

type meteredTransport struct {
	base  http.RoundTripper
	meter *requestMeter
}

func (t meteredTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.Body != nil {
		t.meter.mu.Lock()
		t.meter.started = true
		t.meter.mu.Unlock()
		resp.Body = &meteredBody{ReadCloser: &boundedResponse{ReadCloser: resp.Body, meter: t.meter}, meter: t.meter}
	}
	return resp, err
}

type meteredBody struct {
	io.ReadCloser
	meter *requestMeter
}

func (b *meteredBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.meter.feed(p[:n])
	}
	if err == io.EOF {
		b.meter.end()
	}
	return n, err
}

func (m *requestMeter) end() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalized || m.stopped {
		return
	}
	if len(m.line) > 0 && !m.skipLine {
		m.consumeLine(bytes.TrimSuffix(m.line, []byte{'\r'}))
	}
	if !m.skipEvent && len(m.data) > 0 {
		m.consumeEvent(m.data)
	}
	m.line, m.data = nil, nil
}

func (m *requestMeter) feed(p []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.finalized || m.stopped {
		return
	}
	for len(p) > 0 {
		if m.skipLF {
			m.skipLF = false
			if p[0] == '\n' {
				p = p[1:]
				continue
			}
		}
		i := bytes.IndexAny(p, "\r\n")
		part := p
		if i >= 0 {
			part = p[:i]
		}
		if !m.skipLine {
			if len(m.line)+len(part) > maxMeterEventBytes {
				m.line = nil
				m.skipLine, m.skipEvent, m.invalid = true, true, true
			} else {
				m.line = append(m.line, part...)
			}
		}
		if i < 0 {
			return
		}
		if !m.skipLine {
			m.consumeLine(m.line)
		}
		m.line = m.line[:0]
		m.skipLine = false
		m.skipLF = p[i] == '\r'
		if m.stopped {
			return
		}
		p = p[i+1:]
	}
}

func (m *requestMeter) consumeLine(line []byte) {
	if len(line) == 0 {
		if !m.skipEvent && len(m.data) > 0 {
			m.consumeEvent(m.data)
		}
		m.data = m.data[:0]
		m.skipEvent = false
		return
	}
	if m.skipEvent || !bytes.HasPrefix(line, []byte("data:")) {
		return
	}
	data := bytes.TrimPrefix(line[5:], []byte{' '})
	if len(m.data)+len(data)+1 > maxMeterEventBytes {
		m.skipEvent, m.invalid = true, true
		m.data = nil
		return
	}
	if len(m.data) > 0 {
		m.data = append(m.data, '\n')
	}
	m.data = append(m.data, data...)
}

func (m *requestMeter) consumeEvent(data []byte) {
	var event struct {
		Type    string `json:"type"`
		Message struct {
			Model string                     `json:"model"`
			Usage map[string]json.RawMessage `json:"usage"`
		} `json:"message"`
		Usage map[string]json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		m.invalid = true
		return
	}
	switch event.Type {
	case "message_start":
		if event.Message.Model != "" {
			m.model = event.Message.Model
		}
		m.mergeUsage(event.Message.Usage)
	case "message_delta":
		m.mergeUsage(event.Usage)
		if raw, ok := event.Usage["output_tokens"]; ok && validUsageCount(raw) {
			m.finalOutput = true
		} else {
			var iterations []json.RawMessage
			if json.Unmarshal(event.Usage["iterations"], &iterations) == nil && len(iterations) > 0 {
				m.finalOutput = true
			}
		}
	case "message_stop":
		m.stopped = true
	case "error":
		m.invalid = true
	}
}

// Usage events are cumulative partial snapshots, not deltas. Preserve
// omitted fields and explicit zero values, including nested tool counters.
func (m *requestMeter) mergeUsage(patch map[string]json.RawMessage) {
	if m.usage == nil {
		m.usage = map[string]json.RawMessage{}
	}
	for key, raw := range patch {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		switch key {
		case "input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens":
			if !validUsageCount(raw) {
				m.invalid = true
				continue
			}
		case "server_tool_use", "cache_creation":
			var nested map[string]json.RawMessage
			if json.Unmarshal(raw, &nested) != nil {
				m.invalid = true
				continue
			}
			previous := map[string]json.RawMessage{}
			_ = json.Unmarshal(m.usage[key], &previous)
			for field, count := range nested {
				if bytes.Equal(bytes.TrimSpace(count), []byte("null")) {
					continue
				}
				if (key == "server_tool_use" && field != "web_search_requests" && field != "web_fetch_requests") ||
					(key == "cache_creation" && field != "ephemeral_1h_input_tokens" && field != "ephemeral_5m_input_tokens") {
					continue
				}
				if !validUsageCount(count) {
					m.invalid = true
					continue
				}
				previous[field] = count
			}
			raw, _ = json.Marshal(previous)
		case "iterations", "speed", "service_tier":
			// Replace these bounded values instead of accumulating arbitrary
			// provider keys across an unbounded number of usage events.
		default:
			continue
		}
		m.usage[key] = raw
	}
	// Adaptive provider iterations report per-iteration input/output usage.
	// Match goai's normalized totals while retaining the original breakdown.
	if raw, ok := patch["iterations"]; ok {
		var iterations []struct {
			Input  int64 `json:"input_tokens"`
			Output int64 `json:"output_tokens"`
		}
		if json.Unmarshal(raw, &iterations) != nil {
			m.invalid = true
			return
		}
		if len(iterations) > 0 {
			var input, output int64
			for _, iter := range iterations {
				if iter.Input < 0 || iter.Output < 0 || iter.Input > (1<<50)-input || iter.Output > (1<<50)-output {
					m.invalid = true
					return
				}
				input += iter.Input
				output += iter.Output
			}
			m.usage["input_tokens"], _ = json.Marshal(input)
			m.usage["output_tokens"], _ = json.Marshal(output)
		}
	}
}

func validUsageCount(raw json.RawMessage) bool {
	var count int64
	return !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) && json.Unmarshal(raw, &count) == nil && count >= 0 && count <= 1<<50
}

func (m *requestMeter) snapshot() (string, *message.Usage, bool, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *requestMeter) finish() (string, *message.Usage, bool, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finalized = true
	return m.snapshotLocked()
}

func (m *requestMeter) streamStopped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

func (m *requestMeter) snapshotLocked() (string, *message.Usage, bool, bool) {
	var usage *message.Usage
	if len(m.usage) > 0 {
		encoded, _ := json.Marshal(m.usage)
		_ = json.Unmarshal(encoded, &usage)
	}
	_, input := m.usage["input_tokens"]
	_, output := m.usage["output_tokens"]
	return m.model, usage, m.started, m.stopped && !m.invalid && input && output && m.finalOutput
}
