package provider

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

// HePaid implements Provider for transfers, using the HePaid test or live API.
type HePaid struct {
	BaseURL   string // for example https://.../v1, with no trailing slash
	SecretKey string
	Client    *http.Client
}

func NewHePaid(baseURL, secretKey string) *HePaid {
	return &HePaid{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		SecretKey: secretKey,
		// Shorter than Runner.RetryAfter, so a stuck call cannot overlap its own retry.
		Client: &http.Client{Timeout: 20 * time.Second},
	}
}

type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type transferData struct {
	ID            string  `json:"id"`
	Status        string  `json:"status"`
	FailureReason *string `json:"failureReason"`
}

func (e envelope) code() string {
	if e.Error == nil {
		return ""
	}
	return e.Error.Code
}

func (e envelope) message() string {
	if e.Error == nil || e.Error.Message == "" {
		return "the transfer was refused"
	}
	return e.Error.Message
}

// Transfer sends money. The transfer reference doubles as the Idempotency-Key, so
// repeating this call can never send twice.
//
// An error means the outcome is unknown (timeout, network failure, HePaid trouble):
// the caller leaves the transfer pending and tries again later. A definite refusal
// comes back as StatusFailed with no error.
func (h *HePaid) Transfer(ctx context.Context, req TransferRequest) (TransferResult, error) {
	body := map[string]any{
		"reference": req.Reference,
		"amount":    req.Amount,
		"currency":  "NGN",
		"recipient": map[string]string{
			"bankCode":      req.BankCode,
			"accountNumber": req.AccountNumber,
			"accountName":   req.AccountName,
		},
		"narration": "PaySplit transfer",
	}
	status, env, err := h.do(ctx, http.MethodPost, "/transfers", req.Reference, body)
	if err != nil {
		return TransferResult{}, err
	}

	switch {
	case status == http.StatusOK && env.Success:
		return parseTransfer(env.Data)

	// The transfer already exists, so fetch it instead of creating it again.
	case status == http.StatusConflict && env.code() == "duplicate_reference":
		return h.GetTransfer(ctx, req.Reference)

	// Not a verdict on this payment: our key, the rate limit, a request still in
	// flight, or HePaid's own trouble. Leave it pending and retry later.
	case status >= 500 || status == http.StatusTooManyRequests ||
		status == http.StatusUnauthorized || status == http.StatusForbidden ||
		status == http.StatusConflict || env.code() == "idempotency_key_reused":
		return TransferResult{}, fmt.Errorf("hepaid: transfer: status %d %s", status, env.code())

	// Any other 4xx is a definite refusal: bad recipient, insufficient balance, and so on.
	case status >= 400:
		return TransferResult{Status: StatusFailed, FailureReason: env.message()}, nil
	}
	return TransferResult{}, fmt.Errorf("hepaid: transfer: unexpected status %d", status)
}

// GetTransfer looks a transfer up by OUR reference.
func (h *HePaid) GetTransfer(ctx context.Context, reference string) (TransferResult, error) {
	status, env, err := h.do(ctx, http.MethodGet, "/transfers/"+url.PathEscape(reference), "", nil)
	if err != nil {
		return TransferResult{}, err
	}
	switch {
	case status == http.StatusOK && env.Success:
		return parseTransfer(env.Data)
	case status == http.StatusNotFound:
		return TransferResult{}, ErrNotFound
	}
	return TransferResult{}, fmt.Errorf("hepaid: get transfer: status %d %s", status, env.code())
}

func parseTransfer(raw json.RawMessage) (TransferResult, error) {
	var d transferData
	if err := json.Unmarshal(raw, &d); err != nil {
		return TransferResult{}, fmt.Errorf("hepaid: unreadable transfer in response")
	}
	res := TransferResult{ProviderReference: d.ID}
	if d.FailureReason != nil {
		res.FailureReason = *d.FailureReason
	}
	switch d.Status {
	case "Succeeded":
		res.Status = StatusSuccess
	case "Failed":
		res.Status = StatusFailed
	case "Reversed":
		res.Status = StatusReversed
	case "Pending", "Processing":
		res.Status = StatusPending
	default:
		return TransferResult{}, fmt.Errorf("hepaid: unknown transfer status %q", d.Status)
	}
	return res, nil
}

// do sends one request. The secret key is only ever put in the Authorization
// header and never appears in an error message.
func (h *HePaid) do(ctx context.Context, method, path, idempotencyKey string, body any) (int, envelope, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, envelope{}, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.BaseURL+path, reader)
	if err != nil {
		return 0, envelope{}, err
	}
	req.Header.Set("Authorization", "Bearer "+h.SecretKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}

	resp, err := h.Client.Do(req)
	if err != nil {
		return 0, envelope{}, fmt.Errorf("hepaid: request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, envelope{}, err
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return resp.StatusCode, envelope{}, fmt.Errorf("hepaid: unreadable response (status %d)", resp.StatusCode)
	}
	return resp.StatusCode, env, nil
}
