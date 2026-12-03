package acpclient

import (
	"strings"
	"testing"
)

// Stream fragments arrive split at arbitrary byte boundaries, so concatenating
// them with a separator corrupts the answer ("P" + "ONG" used to become
// "P\nONG"). Complete messages and final result lines must still be separated.
func TestAppendAnswerJoinsStreamFragments(t *testing.T) {
	got := ""
	for _, chunk := range []string{"P", "ONG"} {
		got = appendAnswer(got, chunk, true)
	}
	if got != "PONG" {
		t.Fatalf("stream fragments: got %q, want %q", got, "PONG")
	}

	// A delta continues the message it follows, even after a full message.
	got = appendAnswer(got, "!", true)
	if got != "PONG!" {
		t.Fatalf("delta after message: got %q, want %q", got, "PONG!")
	}

	// Non-delta content is a complete message: it starts a new line.
	got = appendAnswer(got, "second message", false)
	if got != "PONG!\nsecond message" {
		t.Fatalf("full message: got %q, want %q", got, "PONG!\nsecond message")
	}
}

// The answer cap must still hold and mark truncation exactly once.
func TestAppendAnswerCapAndTruncationMarker(t *testing.T) {
	got := ""
	for i := 0; i < 200; i++ {
		got = appendAnswer(got, strings.Repeat("x", 1000), true)
	}
	if len(got) > answerCap+len("…(截断)") {
		t.Fatalf("answer exceeded cap: %d bytes", len(got))
	}
	if !strings.HasSuffix(got, "…(截断)") {
		t.Fatalf("missing truncation marker: %q", got[max(0, len(got)-20):])
	}
	if n := strings.Count(got, "…(截断)"); n != 1 {
		t.Fatalf("truncation marker appended %d times", n)
	}
	// Further chunks are dropped rather than growing the string.
	before := got
	if after := appendAnswer(got, "more", true); after != before {
		t.Fatalf("chunk after truncation changed the answer")
	}
}
