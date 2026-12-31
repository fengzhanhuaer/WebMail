package mail

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"mime"
	netmail "net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"

	"webmail/internal/db"
)

func init() {
	// Register Chinese, Japanese, Korean, and Windows charsets so QQ/163/legacy emails never garble.
	charsets := map[string]encoding.Encoding{
		"utf8":            encoding.Nop,
		"utf_8":           encoding.Nop,
		"us-ascii":        encoding.Nop,
		"ascii":           encoding.Nop,
		"ansi_x3.4-1968":  encoding.Nop,
		"gb18030":         simplifiedchinese.GB18030,
		"gbk":             simplifiedchinese.GBK,
		"x-gbk":           simplifiedchinese.GBK,
		"cp936":           simplifiedchinese.GB18030,
		"ms936":           simplifiedchinese.GB18030,
		"chinese":         simplifiedchinese.GB18030,
		"gb2312":          simplifiedchinese.GB18030, // GB18030 is a strict superset of GB2312/GBK
		"gb2312-80":       simplifiedchinese.GB18030,
		"gb_2312":         simplifiedchinese.GB18030,
		"gb_2312-80":      simplifiedchinese.GB18030,
		"csgb2312":        simplifiedchinese.GB18030,
		"csiso58gb231280": simplifiedchinese.GB18030,
		"iso-ir-58":       simplifiedchinese.GB18030,
		"hz-gb-2312":      simplifiedchinese.HZGB2312,
		"big5":            traditionalchinese.Big5,
		"big5-hkscs":      traditionalchinese.Big5,
		"euc-jp":          japanese.EUCJP,
		"shift_jis":       japanese.ShiftJIS,
		"shift-jis":       japanese.ShiftJIS,
		"iso-2022-jp":     japanese.ISO2022JP,
		"euc-kr":          korean.EUCKR,
		"ks_c_5601-1987":  korean.EUCKR,
		"windows-1250":    charmap.Windows1250,
		"windows-1251":    charmap.Windows1251,
		"windows-1252":    charmap.Windows1252,
		"windows-1254":    charmap.Windows1254,
		"latin1":          charmap.ISO8859_1,
		"iso8859-1":       charmap.ISO8859_1,
		"iso_8859-1":      charmap.ISO8859_1,
		"iso-8859-1":      charmap.ISO8859_1,
		"iso-8859-2":      charmap.ISO8859_2,
		"iso-8859-15":     charmap.ISO8859_15,
		"koi8-r":          charmap.KOI8R,
		"utf-16":          unicode.UTF16(unicode.LittleEndian, unicode.UseBOM),
		"utf-16le":        unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM),
		"utf-16be":        unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM),
	}
	for name, enc := range charsets {
		charset.RegisterEncoding(name, enc)
	}
}

var (
	reStyleScript  = regexp.MustCompile(`(?is)<(script|style|head)[^>]*>.*?</(script|style|head)>`)
	reHTMLTags     = regexp.MustCompile(`(?s)<[^>]*>`)
	reMultiSpace   = regexp.MustCompile(`\s+`)
	reHTMLCharset  = regexp.MustCompile(`(?i)<meta[^>]+charset\s*=\s*["']?\s*([a-zA-Z0-9._-]+)`)
)

// ParseRawMessage parses an RFC 5322 email into a db.MessageDetail and stores attachments
// inside accountAttDir (<DataDir>/accounts/<db_dir>/attachments) using portable relative paths.
func ParseRawMessage(raw []byte, accountAttDir, accountID, folderID string, uid uint32) (*db.MessageDetail, error) {
	msgID := uuid.NewString()
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		// Graceful fallback if MIME headers are slightly malformed
		rawBody := extractRawBodyFallback(raw)
		snippet := makeSnippet(rawBody, "")
		return &db.MessageDetail{
			MessageSummary: db.MessageSummary{
				ID:        msgID,
				AccountID: accountID,
				FolderID:  folderID,
				UID:       uid,
				Subject:   "(解析异常的邮件)",
				Snippet:   snippet,
				Date:      time.Now().UTC(),
				SizeBytes: int64(len(raw)),
			},
			BodyText: rawBody,
		}, nil
	}

	h := mr.Header
	rawSubject := h.Get("Subject")
	var subject string
	if rawSubject != "" {
		subject = strings.TrimSpace(db.DecodeRFC2047(rawSubject))
	} else {
		subject, _ = h.Subject()
		subject = strings.TrimSpace(db.DecodeRFC2047(subject))
	}
	if subject == "" {
		subject = "(无主题)"
	}

	date, err := h.Date()
	if err != nil || date.IsZero() {
		date = time.Now().UTC()
	}

	var fromName, fromEmail string
	if fromList := parseAddrList(h, "From"); len(fromList) > 0 {
		fromName = fromList[0].Name
		fromEmail = fromList[0].Email
	}
	toAddrs := parseAddrList(h, "To")
	ccAddrs := parseAddrList(h, "Cc")
	bccAddrs := parseAddrList(h, "Bcc")

	var replyTo string
	if rt := parseAddrList(h, "Reply-To"); len(rt) > 0 {
		replyTo = rt[0].Email
	}

	messageIDHeader, _ := h.MessageID()
	inReplyTo := strings.TrimSpace(h.Get("In-Reply-To"))
	references := strings.TrimSpace(h.Get("References"))

	var bodyTextBuilder, bodyHTMLBuilder strings.Builder
	var attachments []db.Attachment
	hasNonInlineAtt := false
	sawStructuredMIME := false

	if topCT, _, err := h.ContentType(); err == nil && strings.HasPrefix(strings.ToLower(topCT), "multipart/") {
		sawStructuredMIME = true
	}

	attDir := accountAttDir

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil && !message.IsUnknownCharset(err) {
			// Continue with what we already parsed rather than failing the whole message
			break
		}
		if p == nil {
			continue
		}
		sawStructuredMIME = true

		switch ph := p.Header.(type) {
		case *mail.InlineHeader:
			ct, params, _ := ph.ContentType()
			ct = strings.ToLower(ct)
			b, _ := io.ReadAll(io.LimitReader(p.Body, 16*1024*1024))
			if strings.HasPrefix(ct, "text/html") {
				bodyHTMLBuilder.WriteString(decodeInlineBodyBytes(b, params["charset"], true))
			} else if strings.HasPrefix(ct, "text/plain") || ct == "" {
				bodyTextBuilder.WriteString(decodeInlineBodyBytes(b, params["charset"], false))
			} else {
				// Inline image or embedded binary (cid:)
				cid := strings.Trim(strings.TrimSpace(ph.Get("Content-ID")), "<>")
				filename := decodeFilename(ph.Get("Content-Disposition"), ct)
				if att, err := saveAttachmentFile(attDir, msgID, filename, ct, cid, true, b); err == nil {
					attachments = append(attachments, att)
				}
			}

		case *mail.AttachmentHeader:
			filename, _ := ph.Filename()
			ct, _, _ := ph.ContentType()
			if filename == "" {
				filename = decodeFilename(ph.Get("Content-Disposition"), ct)
			}
			cid := strings.Trim(strings.TrimSpace(ph.Get("Content-ID")), "<>")
			disp, _, _ := ph.ContentDisposition()
			isInline := strings.EqualFold(disp, "inline") && cid != ""
			b, _ := io.ReadAll(io.LimitReader(p.Body, 32*1024*1024))
			if att, err := saveAttachmentFile(attDir, msgID, filename, ct, cid, isInline, b); err == nil {
				attachments = append(attachments, att)
				if !isInline {
					hasNonInlineAtt = true
				}
			}
		}
	}

	bodyText := bodyTextBuilder.String()
	bodyHTML := bodyHTMLBuilder.String()

	// Only fall back to raw body extraction for non-multipart messages with no parsed parts/attachments.
	// Attachment-only multipart emails legitimately have empty text/html bodies; falling back to raw
	// would dump raw MIME boundaries and base64 attachment payloads into BodyText.
	if !sawStructuredMIME && len(attachments) == 0 && strings.TrimSpace(bodyText) == "" && strings.TrimSpace(bodyHTML) == "" {
		if fallback := extractRawBodyFallback(raw); fallback != "" {
			bodyText = fallback
		}
	}

	// Rewrite cid: inline image references (case-insensitive) to our local attachment endpoint
	if bodyHTML != "" && len(attachments) > 0 {
		for _, att := range attachments {
			if att.ContentID != "" {
				apiURL := fmt.Sprintf("/api/attachments/%s?inline=1", att.ID)
				cidRe := regexp.MustCompile(`(?i)cid:` + regexp.QuoteMeta(att.ContentID))
				bodyHTML = cidRe.ReplaceAllString(bodyHTML, apiURL)
			}
		}
	}

	if bodyText == "" && bodyHTML != "" {
		bodyText = stripHTMLToText(bodyHTML)
	}

	snippet := makeSnippet(bodyText, bodyHTML)
	if snippet == "" && hasNonInlineAtt {
		snippet = "（包含附件）"
	}

	detail := &db.MessageDetail{
		MessageSummary: db.MessageSummary{
			ID:             msgID,
			AccountID:      accountID,
			FolderID:       folderID,
			UID:            uid,
			Subject:        subject,
			FromName:       fromName,
			FromEmail:      fromEmail,
			To:             toAddrs,
			Snippet:        snippet,
			Date:           date.UTC(),
			SizeBytes:      int64(len(raw)),
			HasAttachments: hasNonInlineAtt,
		},
		MessageIDHeader:  messageIDHeader,
		InReplyTo:        inReplyTo,
		ReferencesHeader: references,
		Cc:               ccAddrs,
		Bcc:              bccAddrs,
		ReplyTo:          replyTo,
		BodyText:         bodyText,
		BodyHTML:         bodyHTML,
		Attachments:      attachments,
	}
	return detail, nil
}

func parseAddrList(h mail.Header, key string) []db.Address {
	addrs, err := h.AddressList(key)
	if err == nil && len(addrs) > 0 {
		out := make([]db.Address, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, db.Address{
				Name:  cleanDecodedDisplayName(a.Name),
				Email: strings.TrimSpace(a.Address),
			})
		}
		return out
	}

	// Fallback for non-RFC-strict headers such as "=?UTF-8?B?...?=<user@domain>" (missing space before '<'),
	// raw unencoded 8-bit GBK/GB18030 display names, or unquoted parentheses in decoded display names.
	raw := strings.TrimSpace(h.Get(key))
	if raw == "" {
		return []db.Address{}
	}
	normalized := db.EnsureUTF8(strings.ReplaceAll(raw, "?=<", "?= <"))
	if parsed, pErr := netmail.ParseAddressList(normalized); pErr == nil && len(parsed) > 0 {
		out := make([]db.Address, 0, len(parsed))
		for _, a := range parsed {
			out = append(out, db.Address{
				Name:  cleanDecodedDisplayName(a.Name),
				Email: strings.TrimSpace(a.Address),
			})
		}
		return out
	}

	// Last-resort split on comma + angle-bracket extraction so malformed headers never lose addresses
	parts := strings.Split(normalized, ",")
	out := make([]db.Address, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if lt := strings.LastIndex(part, "<"); lt >= 0 {
			if gt := strings.Index(part[lt:], ">"); gt > 1 {
				email := strings.TrimSpace(part[lt+1 : lt+gt])
				name := cleanDecodedDisplayName(part[:lt])
				if strings.Contains(email, "@") {
					out = append(out, db.Address{Name: name, Email: email})
					continue
				}
			}
		}
		if strings.Contains(part, "@") {
			out = append(out, db.Address{Email: strings.Trim(part, "<>\"' ")})
		}
	}
	return out
}

func cleanDecodedDisplayName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "\"'")
	s = db.DecodeRFC2047(s)
	return strings.TrimSpace(strings.Trim(s, "\"'"))
}

func saveAttachmentFile(attDir, msgID, filename, contentType, cid string, isInline bool, data []byte) (db.Attachment, error) {
	attID := uuid.NewString()
	bucket := strings.ToLower(attID[:2])
	bucketDir := filepath.Join(attDir, bucket)
	if err := os.MkdirAll(bucketDir, 0o700); err != nil {
		return db.Attachment{}, err
	}
	safeName := sanitizeFilename(filename)
	if safeName == "" {
		safeName = "attachment.bin"
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	fileName := attID + "_" + safeName
	diskPath := filepath.Join(bucketDir, fileName)
	if err := os.WriteFile(diskPath, data, 0o600); err != nil {
		return db.Attachment{}, err
	}
	return db.Attachment{
		ID:          attID,
		MessageID:   msgID,
		Filename:    safeName,
		ContentType: contentType,
		ContentID:   cid,
		IsInline:    isInline,
		SizeBytes:   int64(len(data)),
		StoragePath: "attachments/" + bucket + "/" + fileName,
	}, nil
}

func decodeFilename(dispHeader, contentType string) string {
	if dispHeader != "" {
		if _, params, err := mime.ParseMediaType(dispHeader); err == nil {
			if fn := params["filename"]; fn != "" {
				return db.DecodeRFC2047(fn)
			}
		}
	}
	if contentType != "" {
		if _, params, err := mime.ParseMediaType(contentType); err == nil {
			if fn := params["name"]; fn != "" {
				return db.DecodeRFC2047(fn)
			}
		}
	}
	return "attachment"
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	replacer := strings.NewReplacer("/", "_", "\\", "_", "..", "_", "\x00", "", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	name = replacer.Replace(name)
	if len(name) > 120 {
		ext := filepath.Ext(name)
		name = name[:100] + ext
	}
	return name
}

func stripHTMLToText(rawHTML string) string {
	s := reStyleScript.ReplaceAllString(rawHTML, " ")
	s = reHTMLTags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func makeSnippet(bodyText, bodyHTML string) string {
	src := strings.TrimSpace(bodyText)
	if src == "" {
		src = stripHTMLToText(bodyHTML)
	}
	src = reMultiSpace.ReplaceAllString(src, " ")
	runes := []rune(src)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return src
}

func decodeInlineBodyBytes(b []byte, declaredCharset string, isHTML bool) string {
	if len(b) == 0 {
		return ""
	}
	if utf8.Valid(b) {
		return string(b)
	}
	cs := strings.TrimSpace(declaredCharset)
	if isHTML && (cs == "" || strings.EqualFold(cs, "utf-8") || strings.EqualFold(cs, "us-ascii")) {
		sample := b
		if len(sample) > 4096 {
			sample = sample[:4096]
		}
		if m := reHTMLCharset.FindSubmatch(sample); len(m) >= 2 {
			cs = string(m[1])
		}
	}
	return db.DecodeBytesToUTF8(b, cs)
}

func extractRawBodyFallback(raw []byte) string {
	var bodyBytes []byte
	if idx := bytes.Index(raw, []byte("\r\n\r\n")); idx >= 0 {
		bodyBytes = bytes.TrimSpace(raw[idx+4:])
	} else if idx := bytes.Index(raw, []byte("\n\n")); idx >= 0 {
		bodyBytes = bytes.TrimSpace(raw[idx+2:])
	} else {
		bodyBytes = bytes.TrimSpace(raw)
	}
	body := db.DecodeBytesToUTF8(bodyBytes, "")
	if looksLikeRawMultipartMIME(body) {
		return ""
	}
	return body
}

func looksLikeRawMultipartMIME(s string) bool {
	if s == "" {
		return false
	}
	sample := s
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	lower := strings.ToLower(sample)
	if strings.Contains(lower, "this is a multi-part message in mime format") &&
		strings.Contains(lower, "content-type:") {
		return true
	}
	if strings.Contains(lower, "content-transfer-encoding: base64") &&
		strings.Contains(lower, "content-disposition:") {
		return true
	}
	return false
}
