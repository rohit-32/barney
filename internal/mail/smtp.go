package mail

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"time"
)

// Message is one outbound email. Body is plain text; headers carry threading
// and the unsubscribe line.
type Message struct {
	FromName    string
	From        string
	To          string
	Subject     string
	Body        string
	InReplyTo   string
	References  string
	Unsubscribe string
	MessageID   string
	Date        time.Time
}

// Bytes renders a UTF-8 plain-text MIME message. Missing Date/Message-ID get
// deterministic values so tests are stable.
func (m Message) Bytes() []byte {
	if m.Date.IsZero() {
		m.Date = time.Now()
	}
	var b bytes.Buffer
	writeHeader := func(k, v string) {
		if v == "" {
			return
		}
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	from := m.From
	if m.FromName != "" {
		from = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", m.FromName), m.From)
	}
	writeHeader("From", from)
	writeHeader("To", m.To)
	writeHeader("Subject", mime.QEncoding.Encode("utf-8", m.Subject))
	writeHeader("Date", m.Date.Format(time.RFC1123Z))
	writeHeader("Message-ID", m.MessageID)
	if m.InReplyTo != "" {
		writeHeader("In-Reply-To", m.InReplyTo)
		if m.References == "" {
			m.References = m.InReplyTo
		}
	}
	writeHeader("References", m.References)
	writeHeader("List-Unsubscribe", m.Unsubscribe)
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(m.Body))
	_ = qp.Close()
	b.WriteString("\r\n")
	return b.Bytes()
}

func smtpSend(c Credential, msg Message) error {
	if c.Host == "" {
		return errors.New("smtp: empty host")
	}
	addr := net.JoinHostPort(c.Host, fmt.Sprint(c.Port))
	var client *smtp.Client
	var err error
	if c.Port == 465 {
		conn, dialErr := tls.Dial("tcp", addr, &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12})
		if dialErr != nil {
			return fmt.Errorf("smtp: dial tls: %w", dialErr)
		}
		client, err = smtp.NewClient(conn, c.Host)
	} else {
		client, err = smtp.Dial(addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: dial: %w", err)
	}
	defer client.Close()
	if c.Port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp: starttls: %w", err)
			}
		}
	}
	if c.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("smtp: auth: %w", err)
		}
	}
	if err := client.Mail(msg.From); err != nil {
		return fmt.Errorf("smtp: mail from: %w", err)
	}
	if err := client.Rcpt(msg.To); err != nil {
		return fmt.Errorf("smtp: rcpt: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp: data: %w", err)
	}
	if _, err := w.Write(msg.Bytes()); err != nil {
		return fmt.Errorf("smtp: write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: close: %w", err)
	}
	return client.Quit()
}

// smtpTest logs in without sending a message.
func smtpTest(c Credential) error {
	if c.Host == "" {
		return errors.New("smtp: empty host")
	}
	addr := net.JoinHostPort(c.Host, fmt.Sprint(c.Port))
	var client *smtp.Client
	var err error
	if c.Port == 465 {
		conn, dialErr := tls.Dial("tcp", addr, &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12})
		if dialErr != nil {
			return fmt.Errorf("smtp: dial tls: %w", dialErr)
		}
		client, err = smtp.NewClient(conn, c.Host)
	} else {
		client, err = smtp.Dial(addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: dial: %w", err)
	}
	defer client.Close()
	if c.Port != 465 {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp: starttls: %w", err)
			}
		}
	}
	if c.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("smtp: auth: %w", err)
		}
	}
	return client.Quit()
}
