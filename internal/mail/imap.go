package mail

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

// IMAP is intentionally small: login, select inbox, search since a date and
// fetch bodies. It reads with BODY.PEEK[] and relies on
// internet_message_id dedupe instead of marking messages seen.
type imapConn struct {
	conn net.Conn
	r    *bufio.Reader
	tag  int
}

func dialIMAP(c Credential) (*imapConn, error) {
	host := c.IMAPHost
	if host == "" {
		host = c.Host
	}
	port := c.IMAPPort
	if port == 0 {
		port = 993
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var conn net.Conn
	var err error
	if port == 993 || c.TLS {
		conn, err = tls.Dial("tcp", addr, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = net.Dial("tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("imap: dial: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(45 * time.Second))
	ic := &imapConn{conn: conn, r: bufio.NewReader(conn)}
	greeting, err := ic.r.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("imap: greeting: %w", err)
	}
	if strings.HasPrefix(strings.ToUpper(greeting), "* BYE") {
		conn.Close()
		return nil, fmt.Errorf("imap: server said %s", strings.TrimSpace(greeting))
	}
	if port != 993 && !c.TLS {
		if _, err := ic.command("STARTTLS"); err == nil {
			tlsConn := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
			if err := tlsConn.Handshake(); err != nil {
				conn.Close()
				return nil, fmt.Errorf("imap: starttls: %w", err)
			}
			ic.conn = tlsConn
			ic.r = bufio.NewReader(tlsConn)
		}
	}
	return ic, nil
}

func (ic *imapConn) Close() error { return ic.conn.Close() }

func quoteIMAP(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// command sends one command and returns every literal in the response.
func (ic *imapConn) command(format string, args ...any) ([][]byte, error) {
	ic.tag++
	tag := fmt.Sprintf("a%03d", ic.tag)
	line := fmt.Sprintf("a%03d %s\r\n", ic.tag, fmt.Sprintf(format, args...))
	if _, err := ic.conn.Write([]byte(line)); err != nil {
		return nil, err
	}
	var literals [][]byte
	var statusLine string
	for {
		raw, err := ic.r.ReadString('\n')
		if err != nil {
			return literals, fmt.Errorf("imap: read: %w", err)
		}
		trimmed := strings.TrimRight(raw, "\r\n")
		if strings.HasPrefix(raw, tag+" ") {
			statusLine = trimmed
			break
		}
		// Literal: the line ends with {n}[+]; read exactly n bytes.
		if open := strings.LastIndex(trimmed, "{"); open >= 0 && strings.HasSuffix(trimmed, "}") {
			sizeText := trimmed[open+1 : len(trimmed)-1]
			sizeText = strings.TrimSuffix(sizeText, "+")
			if n, err := strconv.Atoi(sizeText); err == nil && n >= 0 && n < 32<<20 {
				buf := make([]byte, n)
				if _, err := io.ReadFull(ic.r, buf); err != nil {
					return literals, fmt.Errorf("imap: literal: %w", err)
				}
				literals = append(literals, buf)
			}
		}
	}
	upper := strings.ToUpper(statusLine)
	if strings.Contains(upper, " NO ") || strings.Contains(upper, " BAD ") {
		return literals, fmt.Errorf("imap: %s", statusLine)
	}
	return literals, nil
}

// Received is one message fetched from a mailbox.
type Received struct {
	From      string
	Subject   string
	Body      string
	MessageID string
	At        time.Time
}

func imapPoll(c Credential, since time.Time) ([]Received, error) {
	ic, err := dialIMAP(c)
	if err != nil {
		return nil, err
	}
	defer ic.Close()
	if _, err := ic.command("LOGIN %s %s", quoteIMAP(c.Username), quoteIMAP(c.Password)); err != nil {
		return nil, err
	}
	if _, err := ic.command("SELECT INBOX"); err != nil {
		return nil, err
	}
	if since.IsZero() {
		since = time.Now().AddDate(0, 0, -3)
	}
	literals, err := ic.command("UID SEARCH SINCE %s", since.Format("02-Jan-2006"))
	if err != nil {
		return nil, err
	}
	var uids []string
	for _, lit := range literals {
		uids = append(uids, strings.Fields(string(lit))...)
	}
	// Some servers return the search result inline without a literal.
	if len(uids) == 0 {
		return nil, nil
	}
	if len(uids) > 25 {
		uids = uids[len(uids)-25:]
	}
	out := make([]Received, 0, len(uids))
	for _, uid := range uids {
		msgs, err := ic.command("UID FETCH %s (BODY.PEEK[])", uid)
		if err != nil {
			continue
		}
		for _, raw := range msgs {
			if msg, ok := parseRFC822(raw); ok {
				out = append(out, msg)
			}
		}
	}
	_, _ = ic.command("LOGOUT")
	return out, nil
}

func imapTest(c Credential) error {
	ic, err := dialIMAP(c)
	if err != nil {
		return err
	}
	defer ic.Close()
	if _, err := ic.command("LOGIN %s %s", quoteIMAP(c.Username), quoteIMAP(c.Password)); err != nil {
		return err
	}
	_, err = ic.command("SELECT INBOX")
	return err
}

func parseRFC822(raw []byte) (Received, bool) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Received{}, false
	}
	dec := new(mime.WordDecoder)
	subject, _ := dec.DecodeHeader(msg.Header.Get("Subject"))
	from := msg.Header.Get("From")
	if addr, err := mail.ParseAddress(from); err == nil {
		from = addr.Address
	}
	body, _ := io.ReadAll(io.LimitReader(msg.Body, 1<<20))
	decoded := decodeBody(msg.Header.Get("Content-Transfer-Encoding"), body)
	at := time.Now()
	if d, err := msg.Header.Date(); err == nil {
		at = d
	}
	id := strings.TrimSpace(msg.Header.Get("Message-Id"))
	if id == "" {
		id = fmt.Sprintf("imap-%s-%d", from, at.UnixNano())
	}
	return Received{From: from, Subject: subject, Body: strings.TrimSpace(decoded), MessageID: id, At: at}, true
}

func decodeBody(encoding string, body []byte) string {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		if decoded, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body))); err == nil {
			return string(decoded)
		}
	case "base64":
		if decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(body), "\n", "")); err == nil {
			return string(decoded)
		}
	}
	return string(body)
}
