package db

import (
	"bytes"
	"encoding/base64"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

var reRFC2047Word = regexp.MustCompile(`=\?([^? \t\r\n]+)\?([bBqQ])\?([^? \t\r\n]*)\?=`)

type encodedChunk struct {
	start   int
	end     int
	charset string
	raw     []byte
}

// DecodeRFC2047 decodes RFC 2047 encoded-words (=?charset?B/Q?text?=) tolerantly.
// Unlike Go's strict net/mail decoder, it handles:
//   - encoded-words wrapped inside quoted-strings ("=?UTF-8?Q?...?=")
//   - encoded-words glued to adjacent tokens without whitespace (=?UTF-8?B?...?=<addr>)
//   - consecutive encoded-words whose multi-byte UTF-8/GBK characters are split across word boundaries
//   - common CJK and legacy charsets (GB18030/GBK/GB2312/Big5/Shift_JIS/EUC-KR/Latin1)
func DecodeRFC2047(s string) string {
	if !strings.Contains(s, "=?") {
		return EnsureUTF8(s)
	}

	matches := reRFC2047Word.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return EnsureUTF8(s)
	}

	chunks := make([]encodedChunk, 0, len(matches))
	for _, m := range matches {
		cs := strings.ToLower(strings.TrimSpace(s[m[2]:m[3]]))
		// Strip optional RFC 2231 language tag (e.g. "utf-8*zh-cn" -> "utf-8")
		if idx := strings.IndexByte(cs, '*'); idx >= 0 {
			cs = cs[:idx]
		}
		enc := strings.ToUpper(s[m[4]:m[5]])
		payload := s[m[6]:m[7]]

		var raw []byte
		var ok bool
		if enc == "B" {
			raw, ok = decodeRFC2047Base64(payload)
		} else {
			raw, ok = decodeRFC2047Q(payload)
		}
		if !ok {
			continue
		}
		chunks = append(chunks, encodedChunk{
			start:   m[0],
			end:     m[1],
			charset: cs,
			raw:     raw,
		})
	}
	if len(chunks) == 0 {
		return EnsureUTF8(s)
	}

	var out strings.Builder
	pos := 0
	for i := 0; i < len(chunks); {
		ch := chunks[i]
		if ch.start > pos {
			out.WriteString(EnsureUTF8(s[pos:ch.start]))
		}

		// Merge consecutive encoded-words separated only by whitespace when they share the same charset.
		// This obeys RFC 2047 §6.2 and prevents mojibake when a multi-byte UTF-8/GBK char is split across words.
		var merged bytes.Buffer
		merged.Write(ch.raw)
		cs := ch.charset
		end := ch.end
		j := i + 1
		for j < len(chunks) {
			between := s[end:chunks[j].start]
			if strings.TrimSpace(between) != "" {
				break
			}
			if chunks[j].charset != cs {
				// Still omit whitespace between adjacent encoded-words of different charsets per RFC 2047 §6.2
				break
			}
			merged.Write(chunks[j].raw)
			end = chunks[j].end
			j++
		}
		out.WriteString(decodeCharsetBytes(cs, merged.Bytes()))
		pos = end

		// If the next chunk has a different charset and is separated only by whitespace, skip that whitespace too
		if j < len(chunks) && strings.TrimSpace(s[pos:chunks[j].start]) == "" {
			pos = chunks[j].start
		}
		i = j
	}
	if pos < len(s) {
		out.WriteString(EnsureUTF8(s[pos:]))
	}
	return EnsureUTF8(out.String())
}

// EnsureUTF8 guarantees a valid UTF-8 string. If s already contains valid UTF-8, it returns s
// immediately with zero allocations. Otherwise (e.g. raw unencoded 8-bit GBK/GB18030 headers or
// charset-less bodies from legacy QQ/Tencent/163 emails), it auto-detects and decodes to UTF-8.
func EnsureUTF8(s string) string {
	if s == "" || utf8.ValidString(s) {
		return s
	}
	return DecodeBytesToUTF8([]byte(s), "")
}

// DecodeBytesToUTF8 decodes raw bytes into valid UTF-8 using declaredCharset if recognized,
// falling back to GB18030 (superset of GBK/GB2312) and other CJK/legacy encodings when the bytes
// are not valid UTF-8.
func DecodeBytesToUTF8(data []byte, declaredCharset string) string {
	if len(data) == 0 {
		return ""
	}
	if enc := lookupCharsetEncoding(declaredCharset); enc != nil {
		if decoded, err := io.ReadAll(enc.NewDecoder().Reader(bytes.NewReader(data))); err == nil && utf8.Valid(decoded) {
			return string(decoded)
		}
	}
	if utf8.Valid(data) {
		return string(data)
	}

	// Prefer GB18030 first since legacy Chinese emails (QQ Mail / Tencent / 163) overwhelmingly
	// emit raw 8-bit GBK/GB18030 bytes without RFC 2047 encoding or Content-Type charset.
	candidates := []encoding.Encoding{
		simplifiedchinese.GB18030,
		traditionalchinese.Big5,
		japanese.ShiftJIS,
		korean.EUCKR,
		charmap.Windows1252,
	}
	best := ""
	bestInvalid := -1
	for _, enc := range candidates {
		decoded, err := io.ReadAll(enc.NewDecoder().Reader(bytes.NewReader(data)))
		if err != nil {
			continue
		}
		str := string(decoded)
		bad := strings.Count(str, "\uFFFD")
		if bad == 0 {
			return str
		}
		if bestInvalid == -1 || bad < bestInvalid {
			best = str
			bestInvalid = bad
		}
	}
	if best != "" {
		return best
	}
	return strings.ToValidUTF8(string(data), "\uFFFD")
}

func decodeRFC2047Base64(payload string) ([]byte, bool) {
	if b, err := base64.StdEncoding.DecodeString(payload); err == nil {
		return b, true
	}
	if b, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "=")); err == nil {
		return b, true
	}
	return nil, false
}

func decodeRFC2047Q(payload string) ([]byte, bool) {
	buf := make([]byte, 0, len(payload))
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		switch c {
		case '_':
			buf = append(buf, ' ')
		case '=':
			if i+2 < len(payload) {
				if v, err := strconv.ParseUint(payload[i+1:i+3], 16, 8); err == nil {
					buf = append(buf, byte(v))
					i += 2
					continue
				}
			}
			buf = append(buf, c)
		default:
			buf = append(buf, c)
		}
	}
	return buf, true
}

func decodeCharsetBytes(charsetName string, data []byte) string {
	return DecodeBytesToUTF8(data, charsetName)
}

func lookupCharsetEncoding(name string) encoding.Encoding {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "utf-8", "utf8", "utf_8", "us-ascii", "ascii", "ansi_x3.4-1968":
		return nil
	case "gb18030", "gb2312", "gb2312-80", "gb_2312", "gb_2312-80", "x-gb2312", "gb2312_charset", "csgb2312", "csiso58gb231280", "iso-ir-58", "cp936", "ms936", "windows-936", "ibm936", "chinese", "gb":
		return simplifiedchinese.GB18030
	case "gbk", "x-gbk", "gbk2312":
		return simplifiedchinese.GB18030
	case "hz-gb-2312":
		return simplifiedchinese.HZGB2312
	case "big5", "big5-hkscs":
		return traditionalchinese.Big5
	case "euc-jp":
		return japanese.EUCJP
	case "shift_jis", "shift-jis":
		return japanese.ShiftJIS
	case "iso-2022-jp":
		return japanese.ISO2022JP
	case "euc-kr", "ks_c_5601-1987":
		return korean.EUCKR
	case "windows-1250":
		return charmap.Windows1250
	case "windows-1251":
		return charmap.Windows1251
	case "windows-1252":
		return charmap.Windows1252
	case "windows-1254":
		return charmap.Windows1254
	case "latin1", "iso8859-1", "iso_8859-1", "iso-8859-1":
		return charmap.ISO8859_1
	case "iso-8859-2":
		return charmap.ISO8859_2
	case "iso-8859-15":
		return charmap.ISO8859_15
	case "koi8-r":
		return charmap.KOI8R
	case "utf-16":
		return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	case "utf-16le":
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
	case "utf-16be":
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	default:
		return nil
	}
}
