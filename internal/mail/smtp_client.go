package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"net"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/google/uuid"

	"webmail/internal/db"
)

// OutgoingAttachment is an attachment uploaded from the compose modal.
type OutgoingAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// ComposeRequest describes an outgoing email to send via SMTP.
type ComposeRequest struct {
	AccountID        string
	To               []string
	Cc               []string
	Bcc              []string
	Subject          string
	BodyHTML         string
	BodyText         string
	InReplyTo        string
	ReferencesHeader string
	Attachments      []OutgoingAttachment
}

// SendMail builds a MIME message and sends it via the account's SMTP server.
func (s *ClientService) SendMail(ctx context.Context, acc *db.Account, req ComposeRequest) error {
	allRecipients := make([]string, 0, len(req.To)+len(req.Cc)+len(req.Bcc))
	for _, list := range [][]string{req.To, req.Cc, req.Bcc} {
		for _, r := range list {
			r = strings.TrimSpace(r)
			if r != "" {
				allRecipients = append(allRecipients, r)
			}
		}
	}
	if len(allRecipients) == 0 {
		return fmt.Errorf("请至少填写一个收件人邮箱")
	}

	raw, err := buildMIMEMessage(acc, req)
	if err != nil {
		return fmt.Errorf("构建邮件内容失败: %w", err)
	}

	// If this Outlook account uses Microsoft Graph Mail API, send directly via Graph /me/sendMail.
	if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" && s.Store != nil && s.Store.AccountUsesGraphMail(acc.ID) {
		if err := s.SendMailViaGraph(ctx, acc, raw); err != nil {
			return fmt.Errorf("Microsoft Graph 发信失败: %w", err)
		}
		return nil
	}

	if err := s.sendViaSMTP(ctx, acc, allRecipients, raw); err != nil {
		// Automatic Microsoft Graph fallback if Outlook SMTP XOAUTH2 fails
		if acc.Provider == "outlook" && acc.AuthMethod == "oauth2" {
			if graphErr := s.SendMailViaGraph(ctx, acc, raw); graphErr == nil {
				return nil
			}
		}
		return err
	}
	return nil
}

func (s *ClientService) sendViaSMTP(ctx context.Context, acc *db.Account, allRecipients []string, raw []byte) error {

	addr := fmt.Sprintf("%s:%d", acc.SMTPHost, acc.SMTPPort)
	tlsCfg := &tls.Config{ServerName: acc.SMTPHost, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 20 * time.Second}

	var client *smtp.Client
	if strings.EqualFold(acc.SMTPSecurity, "starttls") {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("连接 SMTP 服务器 %s 失败: %w", addr, err)
		}
		client, err = smtp.NewClient(conn, acc.SMTPHost)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			return fmt.Errorf("SMTP STARTTLS 握手失败: %w", err)
		}
	} else {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if err != nil {
			return fmt.Errorf("TLS 连接 SMTP 服务器 %s 失败: %w", addr, err)
		}
		client, err = smtp.NewClient(conn, acc.SMTPHost)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("初始化 SMTP 客户端失败: %w", err)
		}
	}
	defer func() {
		_ = client.Quit()
		_ = client.Close()
	}()

	// Authenticate SMTP
	if acc.AuthMethod == "oauth2" {
		tok, err := s.OAuth.EnsureAccessToken(ctx, acc)
		if err != nil {
			return err
		}
		if err := client.Auth(&smtpXOAuth2Auth{username: acc.Username, token: tok}); err != nil {
			return fmt.Errorf("SMTP XOAUTH2 认证失败: %w", err)
		}
	} else {
		pass, err := s.Vault.Decrypt(acc.PasswordEnc)
		if err != nil {
			return fmt.Errorf("解密密码失败: %w", err)
		}
		// Try PLAIN first, fallback to LOGIN (some QQ/163/Exchange servers prefer LOGIN)
		if err := client.Auth(smtp.PlainAuth("", acc.Username, pass, acc.SMTPHost)); err != nil {
			if loginErr := client.Auth(&smtpLoginAuth{username: acc.Username, password: pass}); loginErr != nil {
				return fmt.Errorf("SMTP 认证失败: %w", err)
			}
		}
	}

	if err := client.Mail(acc.Email); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	for _, rcpt := range allRecipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("SMTP 收件人 %s 被拒绝: %w", rcpt, err)
		}
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}
	if _, err := wc.Write(raw); err != nil {
		_ = wc.Close()
		return fmt.Errorf("写入邮件正文失败: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("提交邮件失败: %w", err)
	}

	// NetEase 163 and some custom servers do not automatically store SMTP sends in Sent folder.
	if acc.Provider == "163" || acc.Provider == "custom" {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = s.AppendToSent(bgCtx, acc, raw)
		}()
	}

	return nil
}

func buildMIMEMessage(acc *db.Account, req ComposeRequest) ([]byte, error) {
	var buf bytes.Buffer

	fromHeader := acc.Email
	if acc.DisplayName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", acc.DisplayName), acc.Email)
	}

	domain := "webmail.local"
	if parts := strings.Split(acc.Email, "@"); len(parts) == 2 && parts[1] != "" {
		domain = parts[1]
	}

	fmt.Fprintf(&buf, "From: %s\r\n", fromHeader)
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(req.To, ", "))
	if len(req.Cc) > 0 {
		fmt.Fprintf(&buf, "Cc: %s\r\n", strings.Join(req.Cc, ", "))
	}
	fmt.Fprintf(&buf, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", req.Subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: <%s@%s>\r\n", uuid.NewString(), domain)
	if req.InReplyTo != "" {
		fmt.Fprintf(&buf, "In-Reply-To: %s\r\n", req.InReplyTo)
	}
	if req.ReferencesHeader != "" {
		fmt.Fprintf(&buf, "References: %s\r\n", req.ReferencesHeader)
	}
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("X-Mailer: WebMail 1.0\r\n")

	plainText := req.BodyText
	if plainText == "" && req.BodyHTML != "" {
		plainText = stripHTMLToText(req.BodyHTML)
	}

	if len(req.Attachments) > 0 {
		mixed := multipart.NewWriter(&buf)
		fmt.Fprintf(&buf, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", mixed.Boundary())

		// Alternative text + html inside mixed
		var altBuf bytes.Buffer
		alt := multipart.NewWriter(&altBuf)
		writeAlternativeParts(alt, plainText, req.BodyHTML)
		_ = alt.Close()

		altHeader := textproto.MIMEHeader{}
		altHeader.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=%q", alt.Boundary()))
		part, err := mixed.CreatePart(altHeader)
		if err != nil {
			return nil, err
		}
		_, _ = part.Write(altBuf.Bytes())

		// Attachments
		for _, att := range req.Attachments {
			ct := att.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			encodedName := mime.QEncoding.Encode("utf-8", att.Filename)
			ah := textproto.MIMEHeader{}
			ah.Set("Content-Type", fmt.Sprintf("%s; name=%q", ct, encodedName))
			ah.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", encodedName))
			ah.Set("Content-Transfer-Encoding", "base64")
			ap, err := mixed.CreatePart(ah)
			if err != nil {
				return nil, err
			}
			writeBase64Lines(ap, att.Data)
		}
		_ = mixed.Close()
	} else {
		alt := multipart.NewWriter(&buf)
		fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", alt.Boundary())
		writeAlternativeParts(alt, plainText, req.BodyHTML)
		_ = alt.Close()
	}

	return buf.Bytes(), nil
}

func writeAlternativeParts(w *multipart.Writer, plainText, htmlBody string) {
	th := textproto.MIMEHeader{}
	th.Set("Content-Type", "text/plain; charset=utf-8")
	th.Set("Content-Transfer-Encoding", "base64")
	if tp, err := w.CreatePart(th); err == nil {
		writeBase64Lines(tp, []byte(plainText))
	}

	if strings.TrimSpace(htmlBody) != "" {
		hh := textproto.MIMEHeader{}
		hh.Set("Content-Type", "text/html; charset=utf-8")
		hh.Set("Content-Transfer-Encoding", "base64")
		if hp, err := w.CreatePart(hh); err == nil {
			writeBase64Lines(hp, []byte(htmlBody))
		}
	}
}

func writeBase64Lines(w interface{ Write([]byte) (int, error) }, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		_, _ = w.Write([]byte(encoded[i:end] + "\r\n"))
	}
}

// smtpXOAuth2Auth implements net/smtp.Auth for XOAUTH2 (Gmail & Outlook).
type smtpXOAuth2Auth struct {
	username string
	token    string
}

func (a *smtpXOAuth2Auth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	resp := []byte(fmt.Sprintf("user=%s\x01auth=Bearer %s\x01\x01", a.username, a.token))
	return "XOAUTH2", resp, nil
}

func (a *smtpXOAuth2Auth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return []byte{}, nil
	}
	return nil, nil
}

// smtpLoginAuth implements net/smtp.Auth for AUTH LOGIN.
type smtpLoginAuth struct {
	username string
	password string
}

func (a *smtpLoginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", []byte{}, nil
}

func (a *smtpLoginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "username"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "password"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected LOGIN challenge: %q", string(fromServer))
	}
}
