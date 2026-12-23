package llm

import (
	"fmt"
	"io"
)

const (
	MaxAPIResponseBytes        = 32 << 20
	MaxSSEEventBytes           = 4 << 20
	MaxResponseBlocks          = 1024
	maxResponseIdentifierBytes = 4096
)

// ResponseLimitError is a terminal local resource error. Retrying the same
// response must not repeatedly consume memory, API budget or execute tools.
type ResponseLimitError struct {
	Resource string
	Limit    int
}

func (e *ResponseLimitError) Error() string {
	return fmt.Sprintf("API response resource limit exceeded: %s (limit %d); request a smaller response", e.Resource, e.Limit)
}

// boundedResponse stops oversized SSE events before the provider parser can
// allocate them, and caps the whole HTTP response including ignored events.
// Counting needs constant memory and handles LF, CRLF and CR separators.
type boundedResponse struct {
	io.ReadCloser
	meter                        *requestMeter
	bytes, eventBytes, lineBytes int
	err                          error
	pendingCR                    bool
}

func (b *boundedResponse) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.err != nil {
		return 0, b.err
	}
	if len(p) > MaxAPIResponseBytes-b.bytes+1 {
		p = p[:MaxAPIResponseBytes-b.bytes+1]
	}
	n, err := b.ReadCloser.Read(p)
	for i, char := range p[:n] {
		b.bytes++
		if b.pendingCR && char != '\n' {
			b.endLine()
			b.pendingCR = false
		}
		b.eventBytes++
		var failure *ResponseLimitError
		if b.bytes > MaxAPIResponseBytes {
			failure = &ResponseLimitError{"HTTP bytes", MaxAPIResponseBytes}
		}
		if b.eventBytes > MaxSSEEventBytes {
			failure = &ResponseLimitError{"SSE event bytes", MaxSSEEventBytes}
		}
		if failure != nil {
			b.err = failure
			b.meter.failResponse(failure)
			_ = b.ReadCloser.Close()
			return i, failure
		}
		if char == '\n' {
			b.endLine()
			b.pendingCR = false
		} else if char == '\r' {
			b.pendingCR = true
		} else {
			b.lineBytes++
		}
	}
	return n, err
}

func (b *boundedResponse) endLine() {
	if b.lineBytes == 0 {
		b.eventBytes = 0
	}
	b.lineBytes = 0
}

func (m *requestMeter) failResponse(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.responseErr, m.invalid = err, true
}

func (m *requestMeter) responseError() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.responseErr
}
