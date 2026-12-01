package render

import "testing"

func TestFormatCodeBlocks(t *testing.T) {
	out := FormatCodeBlocks("hi\n```go\npackage main\nfunc main() {}\n```\nbye")
	if !containsANSI(out) {
		t.Fatalf("expected ANSI colors, got %q", out)
	}
	if !contains(out, "package") || !contains(out, "main") || !contains(out, "hi") || !contains(out, "bye") {
		t.Fatalf("content lost: %q", out)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool { return stringIndex(s, sub) >= 0 })()
}

func containsANSI(s string) bool { return stringIndex(s, "\x1b[") >= 0 }

func stringIndex(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
