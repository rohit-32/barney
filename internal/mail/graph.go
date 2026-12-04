package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// graphToken exchanges a refresh token for an access token.
func graphToken(ctx context.Context, hc *http.Client, c Credential) (string, error) {
	tenant := c.TenantID
	if tenant == "" {
		tenant = "common"
	}
	form := url.Values{
		"client_id":     {c.ClientID},
		"client_secret": {c.ClientSecret},
		"refresh_token": {c.RefreshToken},
		"grant_type":    {"refresh_token"},
		"scope":         {"https://graph.microsoft.com/.default offline_access"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://login.microsoftonline.com/"+tenant+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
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
		return "", fmt.Errorf("microsoft: token %d %s", res.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("microsoft: no access token")
	}
	return out.AccessToken, nil
}

func graphSend(ctx context.Context, hc *http.Client, c Credential, msg Message) error {
	token, err := graphToken(ctx, hc, c)
	if err != nil {
		return err
	}
	payload := map[string]any{
		"message": map[string]any{
			"subject": msg.Subject,
			"body":    map[string]any{"contentType": "Text", "content": msg.Body},
			"toRecipients": []map[string]any{
				{"emailAddress": map[string]string{"address": msg.To}},
			},
			"internetMessageHeaders": internetHeaders(msg),
		},
		"saveToSentItems": true,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://graph.microsoft.com/v1.0/me/sendMail", bytes.NewReader(raw))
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
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		return fmt.Errorf("microsoft: send %d %s", res.StatusCode, truncate(string(body), 300))
	}
	return nil
}

func internetHeaders(msg Message) []map[string]string {
	out := []map[string]string{}
	if msg.InReplyTo != "" {
		out = append(out, map[string]string{"name": "In-Reply-To", "value": msg.InReplyTo})
		ref := msg.References
		if ref == "" {
			ref = msg.InReplyTo
		}
		out = append(out, map[string]string{"name": "References", "value": ref})
	}
	if msg.Unsubscribe != "" {
		out = append(out, map[string]string{"name": "List-Unsubscribe", "value": msg.Unsubscribe})
	}
	return out
}

func graphPoll(ctx context.Context, hc *http.Client, c Credential, since time.Time) ([]Received, error) {
	token, err := graphToken(ctx, hc, c)
	if err != nil {
		return nil, err
	}
	if since.IsZero() {
		since = time.Now().AddDate(0, 0, -3)
	}
	u := "https://graph.microsoft.com/v1.0/me/mailFolders/inbox/messages?$top=25&$select=internetMessageId,from,subject,body,receivedDateTime&$orderby=receivedDateTime desc"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+token)
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("microsoft: poll %d %s", res.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		Value []struct {
			InternetMessageID string `json:"internetMessageId"`
			Subject           string `json:"subject"`
			ReceivedDateTime  string `json:"receivedDateTime"`
			From              struct {
				EmailAddress struct {
					Address string `json:"address"`
				} `json:"emailAddress"`
			} `json:"from"`
			Body struct {
				Content string `json:"content"`
			} `json:"body"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	msgs := make([]Received, 0, len(out.Value))
	for _, m := range out.Value {
		at, _ := time.Parse(time.RFC3339, m.ReceivedDateTime)
		if at.Before(since) {
			continue
		}
		msgs = append(msgs, Received{
			From:      m.From.EmailAddress.Address,
			Subject:   m.Subject,
			Body:      m.Body.Content,
			MessageID: m.InternetMessageID,
			At:        at,
		})
	}
	return msgs, nil
}

// graphTest proves the refresh token works without sending mail.
func graphTest(ctx context.Context, hc *http.Client, c Credential) error {
	_, err := graphToken(ctx, hc, c)
	return err
}
