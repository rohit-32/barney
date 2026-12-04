package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/store"
)

// Service resolves mailbox credentials and dispatches to the right wire
// protocol. It is the only place provider credentials are decrypted.
type Service struct {
	Store *store.Store
	HTTP  *http.Client
	Log   *slog.Logger
	Now   func() time.Time
}

// NewService builds a mail service.
func NewService(st *store.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{Store: st, HTTP: &http.Client{Timeout: 45 * time.Second}, Log: log, Now: func() time.Time { return time.Now().UTC() }}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) credential(ctx context.Context, m store.Mailbox) (Credential, error) {
	raw, ok := s.Store.Credential(ctx, m.CredentialName)
	if !ok {
		if m.Provider == "mock" {
			return Credential{}, nil
		}
		return Credential{}, fmt.Errorf("mail: credential %q missing", m.CredentialName)
	}
	return ParseCredential(m.Provider, raw)
}

// Send delivers one message and returns its Message-ID (also the thread id).
func (s *Service) Send(ctx context.Context, m store.Mailbox, msg Message) (string, error) {
	cred, err := s.credential(ctx, m)
	if err != nil {
		return "", err
	}
	if msg.From == "" {
		msg.From = m.Email
	}
	if msg.FromName == "" {
		msg.FromName = m.DisplayName
	}
	if msg.Date.IsZero() {
		msg.Date = s.now()
	}
	if msg.MessageID == "" {
		msg.MessageID = fmt.Sprintf("<%s@%s>", domain.NewID("m"), domain.DomainOf(m.Email))
	}
	if msg.Unsubscribe == "" {
		msg.Unsubscribe = fmt.Sprintf("<mailto:%s?subject=unsubscribe>", m.Email)
	}
	switch m.Provider {
	case "mock":
		s.Log.Info("mock send", "to", msg.To, "subject", msg.Subject)
	case "microsoft":
		if err := graphSend(ctx, s.HTTP, cred, msg); err != nil {
			return "", err
		}
	case "gmail":
		if cred.RefreshToken != "" {
			if err := gmailSend(ctx, s.HTTP, cred, msg); err != nil {
				return "", err
			}
		} else if err := smtpSend(cred, msg); err != nil {
			return "", err
		}
	case "smtp":
		if err := smtpSend(cred, msg); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("mail: unknown provider %q", m.Provider)
	}
	return msg.MessageID, nil
}

// Test logs in (SMTP + IMAP, or OAuth) without sending anything.
func (s *Service) Test(ctx context.Context, m store.Mailbox) error {
	cred, err := s.credential(ctx, m)
	if err != nil {
		return err
	}
	switch m.Provider {
	case "mock":
		return nil
	case "microsoft":
		return graphTest(ctx, s.HTTP, cred)
	case "gmail":
		if cred.RefreshToken != "" {
			_, err := gmailToken(ctx, s.HTTP, cred)
			return err
		}
		if err := smtpTest(cred); err != nil {
			return err
		}
		return imapTest(cred)
	case "smtp":
		if err := smtpTest(cred); err != nil {
			return err
		}
		return imapTest(cred)
	default:
		return errors.New("mail: unknown provider")
	}
}

// Poll fetches recent inbound messages. The caller dedupes on MessageID.
func (s *Service) Poll(ctx context.Context, m store.Mailbox, since time.Time) ([]Received, error) {
	cred, err := s.credential(ctx, m)
	if err != nil {
		return nil, err
	}
	switch m.Provider {
	case "mock":
		return nil, nil
	case "microsoft":
		return graphPoll(ctx, s.HTTP, cred, since)
	case "gmail":
		if cred.RefreshToken != "" {
			return gmailPoll(ctx, s.HTTP, cred, since)
		}
		return imapPoll(cred, since)
	case "smtp":
		return imapPoll(cred, since)
	default:
		return nil, fmt.Errorf("mail: unknown provider %q", m.Provider)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
