package provider

import (
	"io"
	"testing"
)

func TestStreamSSE(t *testing.T) {
	input := "event: message_start\ndata: {\"type\":\"message_start\"}\n\ndata: {\"x\":1}\n\nevent: message_stop\ndata: {}\n\n"
	var events []string
	_ = streamSSE(stringReader(input), func(event, data string) { events = append(events, event+"|"+data) })
	if len(events) < 3 {
		t.Fatalf("events %v", events)
	}
}

func TestEstimateTokens(t *testing.T) {
	if EstimateTokens("abcd") != 1 {
		t.Fatal("token estimate")
	}
	if EstimateTokens("") != 0 {
		t.Fatal("empty")
	}
}

func stringReader(s string) *reader { return &reader{s: s} }

type reader struct {
	s string
	i int
}

func (r *reader) Read(p []byte) (int, error) {
	if r.i >= len(r.s) {
		return 0, io.EOF
	}
	n := copy(p, r.s[r.i:])
	r.i += n
	return n, nil
}
