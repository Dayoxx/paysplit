package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestZeptoAPIRequestShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Zoho-enczapikey tok-123" {
			t.Errorf("Authorization = %q", got)
		}
		var body struct {
			From struct{ Address, Name string }
			To   []struct {
				EmailAddress struct{ Address string } `json:"email_address"`
			}
			Subject  string
			Textbody string
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.From.Address != "noreply@t.com" || body.From.Name != "PaySplit" ||
			len(body.To) != 1 || body.To[0].EmailAddress.Address != "ada@t.com" ||
			body.Subject != "Hello" || body.Textbody != "Body ₦5,000" {
			t.Errorf("body = %+v", body)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"message":"OK"}`))
	}))
	defer srv.Close()

	s := &ZeptoAPISender{URL: srv.URL, Token: "tok-123", From: "PaySplit <noreply@t.com>"}
	if err := s.Send(ctx, "ada@t.com", "Hello", "Body ₦5,000"); err != nil {
		t.Fatal(err)
	}
}

func TestZeptoAPIFailureNeverLeaksTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"code":"TM_4001","message":"Authentication failed"}}`))
	}))
	defer srv.Close()

	s := &ZeptoAPISender{URL: srv.URL, Token: "secret-token", From: "noreply@t.com"}
	err := s.Send(ctx, "ada@t.com", "Hello", "Body")
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "secret-token") || !strings.Contains(err.Error(), "Authentication failed") {
		t.Fatalf("error = %v", err)
	}
}

func TestNewSenderPicksTheTransport(t *testing.T) {
	if _, err := NewSender(Settings{Transport: "api", Password: "p", From: "a@t.com"}); err != nil {
		t.Errorf("api: %v", err)
	}
	if _, err := NewSender(Settings{Host: "smtp.t.com", Password: "p", From: "a@t.com"}); err != nil {
		t.Errorf("smtp: %v", err)
	}
	for _, bad := range []Settings{
		{Transport: "carrier-pigeon", Password: "p", From: "a@t.com"},
		{Transport: "api", From: "a@t.com"},
	} {
		if _, err := NewSender(bad); err == nil {
			t.Errorf("%+v: want an error", bad)
		}
	}
}
