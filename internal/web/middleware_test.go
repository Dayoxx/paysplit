package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCSRFCheck(t *testing.T) {
	a := &App{}
	h := a.CSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	cases := []struct {
		name, method, origin, site string
		want                       int
	}{
		{"page loads are not checked", "GET", "", "", http.StatusNoContent},
		{"post from our own site", "POST", "http://example.com", "same-origin", http.StatusNoContent},
		{"post with no origin header", "POST", "", "", http.StatusNoContent},
		{"post from another site", "POST", "http://evil.test", "cross-site", http.StatusForbidden},
		{"browser says cross-site", "POST", "", "cross-site", http.StatusForbidden},
		{"origin null, as sent under no-referrer", "POST", "null", "", http.StatusForbidden},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/x", nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.site != "" {
			req.Header.Set("Sec-Fetch-Site", c.site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: status = %d, want %d", c.name, rec.Code, c.want)
		}
	}
}
