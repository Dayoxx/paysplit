package kyc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Bytid verifies BVNs through the Bytid API.
type Bytid struct {
	BaseURL string // https://api.bytid.com/v1 when empty
	APIKey  string
	Client  *http.Client
}

func NewBytid(baseURL, apiKey string) *Bytid {
	if baseURL == "" {
		baseURL = "https://api.bytid.com/v1"
	}
	return &Bytid{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Client:  &http.Client{Timeout: 20 * time.Second},
	}
}

// Only the fields we need. The response also carries the person's full record
// (BVN, phone number, date of birth, ...). It is deliberately left out of this
// struct, so it is never read, stored or logged.
type bvnResponse struct {
	Success bool `json:"success"`
	Data    *struct {
		Reference    string          `json:"reference"`
		Status       string          `json:"status"`
		FieldMatches map[string]bool `json:"field_matches"`
	} `json:"data"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func (b *Bytid) VerifyBVN(ctx context.Context, req BVNRequest) (Result, error) {
	payload, err := json.Marshal(map[string]string{
		"id_number":  req.IDNumber,
		"first_name": req.FirstName,
		"last_name":  req.LastName,
		"dob":        req.DateOfBirth,
	})
	if err != nil {
		return Result{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, b.BaseURL+"/identity/bvn", bytes.NewReader(payload))
	if err != nil {
		return Result{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+b.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := b.Client.Do(httpReq)
	if err != nil {
		return Result{}, errors.New("bytid: request failed") // no details: they could include request data
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}, errors.New("bytid: could not read the response")
	}
	return interpret(resp.StatusCode, raw)
}

// interpret turns a response into a result. Error messages never include the body.
func interpret(status int, raw []byte) (Result, error) {
	var out bvnResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("bytid: unreadable response (status %d)", status)
	}
	if status != http.StatusOK || !out.Success || out.Data == nil {
		code := ""
		if out.Error != nil {
			code = out.Error.Code
		}
		return Result{}, fmt.Errorf("bytid: lookup failed (status %d %s)", status, code)
	}

	d := out.Data
	switch d.Status {
	case "verified":
		m := d.FieldMatches // reading a nil map is safe
		matched := m["first_name"] && m["last_name"] && m["date_of_birth"]
		return Result{Matched: matched, Reference: d.Reference}, nil
	case "not_found":
		return Result{Matched: false, Reference: d.Reference}, nil
	default:
		return Result{}, fmt.Errorf("bytid: lookup inconclusive (status %q)", d.Status)
	}
}
