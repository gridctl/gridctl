package mcp

import (
	"fmt"
	"io"
)

// These limits are not configurable. Leave room for the JSON-RPC
// envelope and SSE framing around a full-size tool result.
const (
	maxDownstreamMessageBytes   = maxToolCallResultBytes + 64<<10
	maxDownstreamErrorBodyBytes = 64 << 10
)

type downstreamResponseTooLargeError struct {
	Server string
	Limit  int64
}

func (e *downstreamResponseTooLargeError) Error() string {
	return fmt.Sprintf("server %q sent a response larger than the gateway's %d-byte limit; the read was stopped and nothing was relayed", e.Server, e.Limit)
}

type downstreamReader struct {
	source io.Reader
	server string
	limit  int64
	count  int64
}

func (r *downstreamReader) Read(p []byte) (int, error) {
	remaining := r.limit - r.count
	if remaining < 0 {
		return 0, &downstreamResponseTooLargeError{r.server, r.limit}
	}
	// Probe for overflow separately so a buffered parser can dispatch
	// an event ending exactly at the limit before reading the next byte.
	if remaining == 0 && len(p) > 0 {
		p = p[:1]
	} else if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := r.source.Read(p)
	r.count += int64(n)
	if r.count > r.limit {
		return 0, &downstreamResponseTooLargeError{r.server, r.limit}
	}
	return n, err
}

func (r *downstreamReader) reset() {
	r.count = 0
}

func (r *downstreamReader) nextEvent(buffered int) {
	r.reset()
	// Bytes already in bufio belong to the next event.
	r.count += int64(buffered)
}
