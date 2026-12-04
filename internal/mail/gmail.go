package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func gmailToken(ctx context.Context, hc *http.Client, c Credential) (string, error) {
	form := url.Values{
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"refresh_token": {c.RefreshToken},
		"grant_type":    {"refresh_token"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://oauth2.googleapis.com/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	res, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("gmail: token %d %s", res.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

func gmailSend(ctx context.Context, hc *http.Client, c Credential, msg Message) error {
	token, err := gmailToken(ctx, hc, c)
	if err != nil {
		return err
	}
	raw := base64.RawURLEncoding.EncodeToString(msg.Bytes())
	body, _ := json.Marshal(map[string]string{"raw": raw})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://gmail.googleapis.com/gmail/v1/users/me/messages/send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+token)
	req.Header.Set("content-type", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		out, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		return fmt.Errorf("gmail: send %d %s", res.StatusCode, truncate(string(out), 300))
	}
	return nil
}

func gmailPoll(ctx context.Context, hc *http.Client, c Credential, since time.Time) ([]Received, error) {
	token, err := gmailToken(ctx, hc, c)
	if err != nil {
		return nil, err
	}
	listURL := "https://gmail.googleapis.com/gmail/v1/users/me/messages?maxResults=25&q=" + url.QueryEscape("in:inbox newer_than:2d")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+token)
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("gmail: list %d %s", res.StatusCode, truncate(string(raw), 300))
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := []Received{}
	for _, m := range list.Messages {
		msg, err := gmailMessage(ctx, hc, token, m.ID)
		if err != nil {
			continue
		}
		if since.IsZero() || !msg.At.Before(since) {
			out = append(out, msg)
		}
	}
	return out, nil
}

func gmailMessage(ctx context.Context, hc *http.Client, token, id string) (Received, error) {
	u := "https://gmail.googleapis.com/gmail/v1/users/me/messages/" + url.PathEscape(id) +
		"?format=metadata&metadataHeaders=From&metadataHeaders=Subject&metadataHeaders=Message-ID&metadataHeaders=Date"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Received{}, err
	}
	req.Header.Set("authorization", "Bearer "+token)
	res, err := hc.Do(req)
	if err != nil {
		return Received{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 300 {
		return Received{}, fmt.Errorf("gmail: message %d", res.StatusCode)
	}
	var m struct {
		ID           string `json:"id"`
		Snippet      string `json:"snippet"`
		InternalDate string `json:"internalDate"`
		Payload      struct {
			Headers []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Received{}, err
	}
	out := Received{Body: m.Snippet, MessageID: m.ID}
	for _, h := range m.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "from":
			out.From = h.Value
		case "subject":
			out.Subject = h.Value
		case "message-id":
			out.MessageID = h.Value
		}
	}
	if ms, err := time.ParseDuration(m.InternalDate + "ms"); err == nil {
		out.At = time.Now().Add(-ms)
	}
	if out.At.IsZero() {
		out.At = time.Now()
	}
	return out, nil
}
