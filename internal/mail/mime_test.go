package mail

import (
	"strings"
	"testing"
)

func TestParseRawMessageHandlesUnknownCharsetNonFatally(t *testing.T) {
	raw := strings.Join([]string{
		"From: Alice <alice@example.com>",
		"To: Bob <bob@example.com>",
		"Subject: Legacy Charset Test",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="b1"`,
		"",
		"--b1",
		`Content-Type: text/plain; charset="x-unknown-custom"`,
		"",
		"Hello fallback plain body",
		"--b1",
		`Content-Type: text/html; charset="utf8"`,
		"",
		"<center><font face=\"Arial\">Hello HTML body</font></center>",
		"--b1--",
		"",
	}, "\r\n")

	detail, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc-1", "folder-1", 42)
	if err != nil {
		t.Fatalf("ParseRawMessage failed: %v", err)
	}
	if !strings.Contains(detail.BodyText, "Hello fallback plain body") {
		t.Fatalf("expected plain body preserved on unknown charset, got %q", detail.BodyText)
	}
	if !strings.Contains(detail.BodyHTML, "Hello HTML body") {
		t.Fatalf("expected HTML body preserved, got %q", detail.BodyHTML)
	}
	if !strings.Contains(detail.Snippet, "Hello fallback plain body") {
		t.Fatalf("unexpected snippet %q", detail.Snippet)
	}
}

func TestParseRawMessageRawBodyFallback(t *testing.T) {
	raw := "From: a@example.com\r\nSubject: Plain\r\n\r\nSimple raw body text"
	detail, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc-1", "folder-1", 1)
	if err != nil {
		t.Fatalf("ParseRawMessage failed: %v", err)
	}
	if !strings.Contains(detail.BodyText, "Simple raw body text") {
		t.Fatalf("expected raw body text, got %q", detail.BodyText)
	}
}
