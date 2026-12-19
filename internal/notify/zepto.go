package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"time"
)

// ZeptoAPISender sends mail through ZeptoMail's HTTPS API (port 443), for hosts that
// block SMTP ports. The token is only ever put in the Authorization header.
type ZeptoAPISender struct {
	URL    string // https://api.zeptomail.com/v1.1/email when empty
	Token  string
	From   string
	Client *http.Client
}

func (z *ZeptoAPISender) Send(ctx context.Context, to, subject, body string) error {
	from, err := mail.ParseAddress(z.From)
	if err != nil {
		return errors.New("zeptomail: the sender address is not valid")
	}
	rcpt, err := mail.ParseAddress(to)
	if err != nil {
		return errors.New("zeptomail: the recipient address is not valid")
	}

	sender := map[string]string{"address": from.Address}
	if from.Name != "" {
		sender["name"] = from.Name
	}
	payload, err := json.Marshal(map[string]any{
		"from":     sender,
		"to":       []any{map[string]any{"email_address": map[string]string{"address": rcpt.Address}}},
		"subject":  cleanHeader(subject),
		"textbody": body,
	})
	if err != nil {
		return err
	}

	url := z.URL
	if url == "" {
		url = "https://api.zeptomail.com/v1.1/email"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Zoho-enczapikey "+z.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := z.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("zeptomail: request failed") // no details: they could include the token
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 == 2 {
		return nil
	}
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	json.Unmarshal(raw, &e)
	return fmt.Errorf("zeptomail: status %d %s %s", resp.StatusCode, e.Error.Code, e.Error.Message)
}
