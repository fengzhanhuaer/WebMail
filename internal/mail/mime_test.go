package mail

import (
	"errors"
	"os"
	"path/filepath"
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

func TestParseRawMessageDecodesNonStrictRFC2047Addresses(t *testing.T) {
	// Real-world Coremail/Enterprise headers:
	// 1) Missing whitespace between encoded-word and <addr>
	// 2) Quoted or adjacent Q-encoded display name containing parentheses
	raw := strings.Join([]string{
		"From: =?UTF-8?B?5pu55L+K6Zu3?=<caojunlei@ieslab.cn>",
		`To: "=?UTF-8?Q?fengzhanhua=28=E5=86=AF=E5=8D=A0?= =?UTF-8?Q?=E5=8D=8E=29?=" <fengzhanhua@ieslab.cn>`,
		"Cc: =?UTF-8?Q?fengzhanhua=28=E5=86=AF=E5=8D=A0?= =?UTF-8?Q?=E5=8D=8E=29?= <fengzhanhua@ieslab.cn>",
		"Subject: =?UTF-8?B?5rWL6K+V?= =?UTF-8?B?5qCH6aKY?=",
		"",
		"Body content",
	}, "\r\n")

	detail, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc-1", "folder-1", 99)
	if err != nil {
		t.Fatalf("ParseRawMessage failed: %v", err)
	}
	if detail.FromName != "曹俊雷" || detail.FromEmail != "caojunlei@ieslab.cn" {
		t.Fatalf("unexpected From: name=%q email=%q", detail.FromName, detail.FromEmail)
	}
	if len(detail.To) != 1 || detail.To[0].Name != "fengzhanhua(冯占华)" || detail.To[0].Email != "fengzhanhua@ieslab.cn" {
		t.Fatalf("unexpected To: %+v", detail.To)
	}
	if len(detail.Cc) != 1 || detail.Cc[0].Name != "fengzhanhua(冯占华)" || detail.Cc[0].Email != "fengzhanhua@ieslab.cn" {
		t.Fatalf("unexpected Cc: %+v", detail.Cc)
	}
	if detail.Subject != "测试标题" {
		t.Fatalf("unexpected Subject: %q", detail.Subject)
	}
}

func TestParseRawMessageSavesAttachmentsInPrefixBucket(t *testing.T) {
	attDir := t.TempDir()
	raw := strings.Join([]string{
		"From: Alice <alice@example.com>",
		"To: Bob <bob@example.com>",
		"Subject: With Attachment",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="mix1"`,
		"",
		"--mix1",
		`Content-Type: text/plain; charset="utf-8"`,
		"",
		"See attached.",
		"--mix1",
		`Content-Type: text/plain; name="report.txt"`,
		`Content-Disposition: attachment; filename="report.txt"`,
		"",
		"hello attachment payload",
		"--mix1--",
		"",
	}, "\r\n")

	detail, err := ParseRawMessage([]byte(raw), attDir, "acc-1", "folder-1", 7)
	if err != nil {
		t.Fatalf("ParseRawMessage failed: %v", err)
	}
	if len(detail.Attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(detail.Attachments))
	}
	att := detail.Attachments[0]
	bucket := strings.ToLower(att.ID[:2])
	expectedRel := "attachments/" + bucket + "/" + att.ID + "_report.txt"
	if att.StoragePath != expectedRel {
		t.Fatalf("expected bucketed storage path %q, got %q", expectedRel, att.StoragePath)
	}
	diskPath := filepath.Join(attDir, bucket, att.ID+"_report.txt")
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("expected attachment file at %s: %v", diskPath, err)
	}
}

func TestIsRateLimitErrorDetection(t *testing.T) {
	if !IsRateLimitError(errors.New("imap: NO FETCH Fetch volume limit exceed")) {
		t.Fatalf("expected 163 Fetch volume limit exceed to be detected as rate limit")
	}
	if !IsRateLimitError(ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited sentinel to match")
	}
	if IsRateLimitError(errors.New("imap: NO SELECT Mailbox does not exist")) {
		t.Fatalf("unexpected rate limit detection on normal IMAP error")
	}
}

func TestParseRawMessageEmptyBodyWithAttachmentDoesNotDumpRawMIME(t *testing.T) {
	// Reproduces Thunderbird attachment-only multipart/mixed email whose text/plain part is blank.
	// Parser must extract the attachment cleanly and keep BodyText empty instead of dumping raw MIME/base64.
	raw := strings.Join([]string{
		"From: zhanhua feng <fengzhanhua@ieslab.cn>",
		"To: libo@ieslab.cn",
		"Subject: 2026年工作考核-4季度-平台组",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="----------GIPs3wISQVeEqy0xUdvU64IY"`,
		"",
		"This is a multi-part message in MIME format.",
		"------------GIPs3wISQVeEqy0xUdvU64IY",
		"Content-Type: text/plain; charset=UTF-8; format=flowed",
		"Content-Transfer-Encoding: 7bit",
		"",
		"",
		"------------GIPs3wISQVeEqy0xUdvU64IY",
		`Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet; name="report.xlsx"`,
		`Content-Disposition: attachment; filename="report.xlsx"`,
		"Content-Transfer-Encoding: base64",
		"",
		"UEsDBBQABgAIAAAAIQB0NlqmegEAAIQFAA==",
		"------------GIPs3wISQVeEqy0xUdvU64IY--",
		"",
	}, "\r\n")

	detail, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc-1", "folder-1", 101)
	if err != nil {
		t.Fatalf("ParseRawMessage failed: %v", err)
	}
	if len(detail.Attachments) != 1 || !detail.HasAttachments {
		t.Fatalf("expected 1 attachment, got len=%d has=%v", len(detail.Attachments), detail.HasAttachments)
	}
	if strings.Contains(detail.BodyText, "MIME format") || strings.Contains(detail.BodyText, "UEsDBB") {
		t.Fatalf("raw MIME leaked into BodyText: %q", detail.BodyText)
	}
	if strings.TrimSpace(detail.BodyText) != "" {
		t.Fatalf("expected blank BodyText, got %q", detail.BodyText)
	}
	if detail.Snippet != "（包含附件）" {
		t.Fatalf("expected attachment snippet, got %q", detail.Snippet)
	}
}
