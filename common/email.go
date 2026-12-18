package common

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"
)

type EmailAttachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

// A delivery must use the same server, TLS policy and credentials throughout,
// even if the administrator edits the mail settings during the handshake.
type smtpSettings struct {
	server             string
	port               int
	from               string
	username           string
	password           string
	implicitTLS        bool
	startTLS           bool
	insecureSkipVerify bool
	forceLogin         bool
}

func smtpSettingsSnapshot() smtpSettings {
	OptionMapRWMutex.RLock()
	defer OptionMapRWMutex.RUnlock()
	return smtpSettings{
		server:             SMTPServer,
		port:               SMTPPort,
		from:               SMTPFrom,
		username:           SMTPAccount,
		password:           SMTPToken,
		implicitTLS:        SMTPSSLEnabled || (SMTPPort == 465 && !SMTPStartTLSEnabled),
		startTLS:           SMTPStartTLSEnabled,
		insecureSkipVerify: SMTPInsecureSkipVerify,
		forceLogin:         SMTPForceAuthLogin,
	}
}

func generateMessageID(from string) (string, error) {
	_, domain, ok := strings.Cut(from, "@")
	if !ok {
		return "", fmt.Errorf("invalid SMTP account")
	}
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UnixNano(), GetRandomString(12), domain), nil
}

func (s smtpSettings) newClient(addr string) (*smtp.Client, error) {
	// Bound the whole exchange, including the greeting, TLS handshake and DATA.
	deadline := time.Now().Add(20 * time.Second)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, err
	}
	config := &tls.Config{
		ServerName:         s.server,
		InsecureSkipVerify: s.insecureSkipVerify, // #nosec G402 -- admin-controlled SMTP compatibility option.
	}
	if s.implicitTLS {
		conn = tls.Client(conn, config)
	}
	client, err := smtp.NewClient(conn, s.server)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if s.startTLS && !s.implicitTLS {
		if supported, _ := client.Extension("STARTTLS"); !supported {
			_ = client.Close()
			return nil, fmt.Errorf("SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(config); err != nil {
			_ = client.Close()
			return nil, err
		}
	}
	return client, nil
}

func SendEmail(subject string, receiver string, content string) error {
	return SendEmailWithAttachments(subject, receiver, content, nil)
}

func SendEmailWithAttachments(subject string, receiver string, content string, attachments []EmailAttachment) error {
	OptionMapRWMutex.RLock()
	provider := OptionMap["EmailProvider"]
	resendKey := OptionMap["ResendApiKey"]
	resendFrom := OptionMap["ResendFrom"]
	systemName := SystemName
	OptionMapRWMutex.RUnlock()
	// One selector controls delivery. Never fall back to a second provider:
	// a failed response does not prove that the first provider did not send.
	switch provider {
	case "resend":
		return sendResendEmail(resendKey, resendFrom, systemName, subject, receiver, content, attachments)
	case "", "smtp": // Preserve existing installations without a selector.
	default:
		return NewMessage("Email sending method must be SMTP or Resend")
	}
	settings := smtpSettingsSnapshot()
	if settings.from == "" { // for compatibility
		settings.from = settings.username
	}
	id, err := generateMessageID(settings.from)
	if err != nil {
		return err
	}
	if settings.server == "" && settings.username == "" {
		return NewMessage("SMTP server is not configured")
	}
	encodedSubject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(subject)))
	var mail []byte
	if len(attachments) == 0 {
		mail = []byte(fmt.Sprintf("To: %s\r\n"+
			"From: %s <%s>\r\n"+
			"Subject: %s\r\n"+
			"Date: %s\r\n"+
			"Message-ID: %s\r\n"+ // 添加 Message-ID 头
			"Content-Type: text/html; charset=UTF-8\r\n\r\n%s\r\n",
			receiver, systemName, settings.from, encodedSubject, time.Now().Format(time.RFC1123Z), id, content))
	} else {
		boundary := "new-api-" + GetRandomString(24)
		var builder strings.Builder
		builder.WriteString(fmt.Sprintf("To: %s\r\n", receiver))
		builder.WriteString(fmt.Sprintf("From: %s <%s>\r\n", systemName, settings.from))
		builder.WriteString(fmt.Sprintf("Subject: %s\r\n", encodedSubject))
		builder.WriteString(fmt.Sprintf("Date: %s\r\n", time.Now().Format(time.RFC1123Z)))
		builder.WriteString(fmt.Sprintf("Message-ID: %s\r\n", id))
		builder.WriteString("MIME-Version: 1.0\r\n")
		builder.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=\"%s\"\r\n\r\n", boundary))
		builder.WriteString(fmt.Sprintf("--%s\r\n", boundary))
		builder.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		builder.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		writeEmailBase64(&builder, []byte(content))
		builder.WriteString("\r\n")
		for _, attachment := range attachments {
			if len(attachment.Content) == 0 {
				continue
			}
			contentType := strings.TrimSpace(attachment.ContentType)
			if contentType == "" {
				contentType = "application/octet-stream"
			}
			filename := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(attachment.Filename)
			if strings.TrimSpace(filename) == "" {
				filename = "attachment"
			}
			mediaType, contentTypeParams, err := mime.ParseMediaType(contentType)
			if err != nil {
				mediaType = "application/octet-stream"
				contentTypeParams = map[string]string{}
			}
			contentTypeParams["name"] = filename
			formattedContentType := mime.FormatMediaType(mediaType, contentTypeParams)
			if formattedContentType == "" {
				formattedContentType = "application/octet-stream"
			}
			disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
			if disposition == "" {
				disposition = "attachment"
			}
			builder.WriteString(fmt.Sprintf("--%s\r\n", boundary))
			builder.WriteString(fmt.Sprintf("Content-Type: %s\r\n", formattedContentType))
			builder.WriteString("Content-Transfer-Encoding: base64\r\n")
			builder.WriteString(fmt.Sprintf("Content-Disposition: %s\r\n\r\n", disposition))
			writeEmailBase64(&builder, attachment.Content)
			builder.WriteString("\r\n")
		}
		builder.WriteString(fmt.Sprintf("--%s--\r\n", boundary))
		mail = []byte(builder.String())
	}
	addr := fmt.Sprintf("%s:%d", settings.server, settings.port)
	client, err := settings.newClient(addr)
	if err != nil {
		return err
	}
	defer client.Close()
	if settings.username != "" && settings.password != "" {
		if err = client.Auth(&smtpAutoAuth{smtpSettings: settings}); err != nil {
			return err
		}
	}
	if err = client.Mail(settings.from); err != nil {
		return err
	}
	for receiver := range strings.SplitSeq(receiver, ";") {
		receiver = strings.TrimSpace(receiver)
		if receiver == "" {
			continue
		}
		if err = client.Rcpt(receiver); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	_, err = w.Write(mail)
	if err != nil {
		return err
	}
	err = w.Close()
	if err != nil {
		return err
	}
	err = client.Quit()
	if err != nil {
		SysError(LogText("failed to send email to %s: %v", receiver, err))
	}
	return err
}

func writeEmailBase64(builder *strings.Builder, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 76 {
		builder.WriteString(encoded[:76])
		builder.WriteString("\r\n")
		encoded = encoded[76:]
	}
	if encoded != "" {
		builder.WriteString(encoded)
		builder.WriteString("\r\n")
	}
}
