package mail

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"webmail/internal/db"
)

func gbk(t *testing.T, s string) string {
	t.Helper()
	b, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatalf("encode gb18030: %v", err)
	}
	return string(b)
}

func TestParseRawMessageRaw8BitGBKHeadersAndBody(t *testing.T) {
	raw := "From: " + gbk(t, "腾讯企业微信") + " <980788922@qq.com>\r\n" +
		"To: me@example.com\r\n" +
		"Subject: " + gbk(t, "欢迎使用企业微信") + "\r\n" +
		"Date: Thu, 31 Dec 2026 13:09:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" +
		gbk(t, "用企业微信管理微信客户关系和合作伙伴")

	d, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc", "fld", 1)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if d.Subject != "欢迎使用企业微信" {
		t.Fatalf("subject garbled: %q", d.Subject)
	}
	if d.FromName != "腾讯企业微信" {
		t.Fatalf("from name garbled: %q", d.FromName)
	}
	if !strings.Contains(d.BodyText, "用企业微信管理微信客户关系") || !utf8.ValidString(d.Snippet) {
		t.Fatalf("body/snippet garbled: %q / %q", d.BodyText, d.Snippet)
	}
}

func TestParseRawMessageGBKCharsetHTMLWithoutDeclaredHeaderCharset(t *testing.T) {
	html := `<html><head><meta http-equiv="Content-Type" content="text/html; charset=gb2312"></head><body>` +
		gbk(t, "您的验证码是 123456") + `</body></html>`
	raw := "From: a@qq.com\r\nTo: b@example.com\r\nSubject: test\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html\r\n\r\n" + html

	d, err := ParseRawMessage([]byte(raw), t.TempDir(), "acc", "fld", 2)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !strings.Contains(d.BodyHTML, "您的验证码是 123456") {
		t.Fatalf("html body garbled: %q", d.BodyHTML)
	}
}

func TestEnsureUTF8KeepsValidAndRepairsGBK(t *testing.T) {
	if got := db.EnsureUTF8("已经是UTF-8"); got != "已经是UTF-8" {
		t.Fatalf("valid utf8 changed: %q", got)
	}
	if got := db.EnsureUTF8(gbk(t, "腾讯微博")); got != "腾讯微博" {
		t.Fatalf("gbk not repaired: %q", got)
	}
}
