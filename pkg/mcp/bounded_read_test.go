package mcp

import (
	"errors"
	"io"
	"strings"
	"testing"
)

type endlessPayload struct{}

func (endlessPayload) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'X'
	}
	return len(p), nil
}

func TestDownstreamReader(t *testing.T) {
	r := &downstreamReader{source: strings.NewReader("abcd1234"), server: "down", limit: 4}
	for _, want := range []string{"abcd", "1234"} {
		got, err := io.ReadAll(io.LimitReader(r, 4))
		if err != nil || string(got) != want {
			t.Fatalf("read %q: %v", got, err)
		}
		r.reset()
	}
	if got, err := io.ReadAll(&downstreamReader{source: strings.NewReader("abcd"), limit: 4}); err != nil || string(got) != "abcd" {
		t.Fatalf("exact limit: %q: %v", got, err)
	}
	for _, source := range []io.Reader{strings.NewReader("abcde"), endlessPayload{}} {
		r := &downstreamReader{source: source, server: "down", limit: 4}
		got, err := io.ReadAll(io.LimitReader(r, 10))
		var large *downstreamResponseTooLargeError
		if !errors.As(err, &large) || large.Server != "down" || large.Limit != 4 || len(got) != 4 {
			t.Fatalf("read %q: %v", got, err)
		}
	}
}
