package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

var ctx = context.Background()

func newClient(t *testing.T, h http.HandlerFunc) *HePaid {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewHePaid(srv.URL+"/v1", "test-key")
}

func reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(body))
}

var request = TransferRequest{
	Reference: "ref-1", Amount: 150000,
	BankCode: "058", AccountNumber: "0123456789", AccountName: "ADA OBI",
}

func TestTransferSendsReferenceAndIdempotencyKey(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/transfers" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "ref-1" {
			t.Errorf("Idempotency-Key = %q, want ref-1", got)
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["reference"] != "ref-1" || body["amount"] != float64(150000) {
			t.Errorf("body = %v", body)
		}
		reply(w, 200, `{"success":true,"data":{"id":"abc","status":"Pending","failureReason":null},"error":null}`)
	})
	res, err := c.Transfer(ctx, request)
	if err != nil || res.Status != StatusPending || res.ProviderReference != "abc" {
		t.Fatalf("res = %+v, err = %v; want pending and id abc", res, err)
	}
}

func TestDuplicateReferenceFetchesTheExistingTransfer(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			reply(w, 409, `{"success":false,"data":null,"error":{"code":"duplicate_reference","message":"exists"}}`)
			return
		}
		if r.URL.Path != "/v1/transfers/ref-1" {
			t.Errorf("path = %s", r.URL.Path)
		}
		reply(w, 200, `{"success":true,"data":{"id":"abc","status":"Succeeded"},"error":null}`)
	})
	res, err := c.Transfer(ctx, request)
	if err != nil || res.Status != StatusSuccess {
		t.Fatalf("res = %+v, err = %v; want success", res, err)
	}
}

func TestRefusalIsADefiniteFailure(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 422, `{"success":false,"data":null,"error":{"code":"invalid_recipient","message":"No account found"}}`)
	})
	res, err := c.Transfer(ctx, request)
	if err != nil || res.Status != StatusFailed || res.FailureReason == "" {
		t.Fatalf("res = %+v, err = %v; want a failed result and no error", res, err)
	}
}

func TestServerErrorLeavesTheOutcomeUnknown(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 500, `{"success":false,"data":null,"error":{"code":"internal_error","message":"oops"}}`)
	})
	if _, err := c.Transfer(ctx, request); err == nil {
		t.Fatal("want an error, so the transfer stays pending and is retried")
	}
}

func TestGetTransferNotFound(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 404, `{"success":false,"data":null,"error":{"code":"not_found","message":"none"}}`)
	})
	if _, err := c.GetTransfer(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
