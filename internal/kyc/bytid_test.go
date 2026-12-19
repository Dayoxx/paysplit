package kyc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newBytid(t *testing.T, h http.HandlerFunc) *Bytid {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewBytid(srv.URL+"/v1", "test-key")
}

func reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(body))
}

var bvnReq = BVNRequest{IDNumber: "22212345642", FirstName: "Adaeze", LastName: "Okafor", DateOfBirth: "1990-01-15"}

func TestRequestShape(t *testing.T) {
	b := newBytid(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/identity/bvn" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		want := map[string]string{"id_number": "22212345642", "first_name": "Adaeze", "last_name": "Okafor", "dob": "1990-01-15"}
		for k, v := range want {
			if body[k] != v {
				t.Errorf("body[%s] = %q, want %q", k, body[k], v)
			}
		}
		reply(w, 200, `{"success":true,"data":{"reference":"r1","status":"verified","field_matches":{"first_name":true,"last_name":true,"date_of_birth":true}},"error":null}`)
	})
	res, err := b.VerifyBVN(ctx, bvnReq)
	if err != nil || !res.Matched || res.Reference != "r1" {
		t.Fatalf("res = %+v, err = %v; want matched with reference r1", res, err)
	}
}

func TestVerifiedButDetailsDoNotMatch(t *testing.T) {
	b := newBytid(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"success":true,"data":{"reference":"r1","status":"verified","field_matches":{"first_name":true,"last_name":false,"date_of_birth":true}},"error":null}`)
	})
	res, err := b.VerifyBVN(ctx, bvnReq)
	if err != nil || res.Matched {
		t.Fatalf("res = %+v, err = %v; want no match and no error", res, err)
	}
}

func TestNotFoundIsNoMatchNotAnError(t *testing.T) {
	b := newBytid(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"success":true,"data":{"reference":"r1","status":"not_found","field_matches":null},"error":null}`)
	})
	res, err := b.VerifyBVN(ctx, bvnReq)
	if err != nil || res.Matched {
		t.Fatalf("res = %+v, err = %v; want no match and no error", res, err)
	}
}

func TestInconclusiveAndServerErrorsAreErrors(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"registry error": {200, `{"success":true,"data":{"reference":"r1","status":"registry_error"},"error":null}`},
		"server error":   {500, `{"success":false,"data":null,"error":{"code":"internal_error"}}`},
		"bad key":        {401, `{"success":false,"data":null,"error":{"code":"unauthorized"}}`},
		"not json":       {200, `<html>oops</html>`},
	}
	for name, c := range cases {
		b := newBytid(t, func(w http.ResponseWriter, r *http.Request) { reply(w, c.status, c.body) })
		if _, err := b.VerifyBVN(ctx, bvnReq); err == nil {
			t.Errorf("%s: want an error, so the user's status stays unchanged", name)
		}
	}
}

func TestErrorsNeverLeakTheBVNOrTheKey(t *testing.T) {
	b := newBytid(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 500, `{"success":false,"data":null,"error":{"code":"internal_error","message":"failed for 22212345642"}}`)
	})
	_, err := b.VerifyBVN(ctx, bvnReq)
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "22212345642") || strings.Contains(err.Error(), "test-key") {
		t.Fatalf("error leaks sensitive data: %v", err)
	}
}
