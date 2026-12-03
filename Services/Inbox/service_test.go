package Inbox

import (
	"context"
	"testing"
)

func TestParseMessagesStringAndObject(t *testing.T) {
	// Composio sometimes returns the Gmail body as a JSON string inside data.
	cases := []string{
		`{"messages":[{"id":"abc","threadId":"t1","subject":"Hello","sender":"A <a@x.com>","labelIds":["INBOX"],"snippet":"hi"}]}`,
		`{"data":{"messages":[{"messageId":"abc","subject":"Hello","from":"A <a@x.com>","labelIds":["INBOX"],"snippet":"hi"}]}}`,
		`"{\"items\":[{\"id\":\"abc\",\"subject\":\"Hello\",\"from\":\"A <a@x.com>\"}]}"`,
	}
	for i, raw := range cases {
		msgs := parseMessages(raw)
		if len(msgs) != 1 {
			t.Fatalf("case %d: got %d messages", i, len(msgs))
		}
		if msgs[0].ID != "abc" || msgs[0].From != "A <a@x.com>" || msgs[0].Subject != "Hello" {
			t.Fatalf("case %d: unexpected %+v", i, msgs[0])
		}
	}
}

func TestSenderAddress(t *testing.T) {
	if got := senderAddress("Jane Doe <jane@example.com>"); got != "jane@example.com" {
		t.Fatalf("got %q", got)
	}
	if got := senderAddress("plain@example.com"); got != "plain@example.com" {
		t.Fatalf("got %q", got)
	}
}

func TestBulkSender(t *testing.T) {
	if !bulkSender("No-Reply <no-reply@shop.com>") {
		t.Fatal("expected bulk sender")
	}
	if bulkSender("Jane <jane@example.com>") {
		t.Fatal("did not expect bulk sender")
	}
}

func TestClassifyRules(t *testing.T) {
	s := &Service{}
	ctx := context.Background()

	// SPAM label wins outright.
	if kind, _, _, conf := s.classify(ctx, message{Labels: []string{"SPAM"}}); kind != "trash" || conf < 0.9 {
		t.Fatalf("spam: got %s %.2f", kind, conf)
	}
	// Promotions archive.
	if kind, _, _, _ := s.classify(ctx, message{Labels: []string{"CATEGORY_PROMOTIONS"}}); kind != "archive" {
		t.Fatalf("promotion: got %s", kind)
	}
	// A real question is important and offers a draft.
	kind, draft, _, _ := s.classify(ctx, message{Subject: "Invoice question", From: "jane@example.com", Snippet: "Can you confirm the total?"})
	if kind != "important" || !draft {
		t.Fatalf("important: got %s draft=%v", kind, draft)
	}
	// With no model wired, the ambiguous middle is left alone.
	if kind, _, _, _ := s.classify(ctx, message{Subject: "Lunch", From: "jane@example.com", Snippet: "see you soon"}); kind != "none" {
		t.Fatalf("ambiguous: got %s", kind)
	}
}

func TestReplySubject(t *testing.T) {
	if got := replySubject("Hello"); got != "Re: Hello" {
		t.Fatalf("got %q", got)
	}
	if got := replySubject("re: already"); got != "re: already" {
		t.Fatalf("got %q", got)
	}
}
