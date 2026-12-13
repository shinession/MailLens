package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The health route answers the launcher of the automatic update: without a session, at the address of the port whatever
// names are allowed, with the status and the version and nothing else.
func TestTheHealthRouteSaysTheVersionToAnybody(t *testing.T) {
	e := newEnv(t, inbox(), func(o *Options) { o.AllowedHosts = []string{"mail.example.com"} })
	for _, host := range []string{"127.0.0.1:8766", "mail.example.com", "evil.example"} {
		req := httptest.NewRequest(http.MethodGet, base+"/api/health", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		var answer map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &answer) != nil {
			t.Fatalf("Host %q: %d %s", host, rec.Code, rec.Body)
		}
		if len(answer) != 2 || answer["status"] != "ok" || answer["version"] != "9.9.9" {
			t.Errorf("Host %q: the answer holds %v", host, answer)
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("headers %v", rec.Header())
		}
	}
	if rec := e.do(http.MethodPost, base+"/api/health", ""); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: %d %v", rec.Code, rec.Header())
	}
	if rec := e.do(http.MethodHead, base+"/api/health", ""); rec.Code != http.StatusOK {
		t.Errorf("HEAD: %d", rec.Code)
	}
	// only that one address: the rest still needs a session, and the route is below the base path
	for _, target := range []string{base + "/api/status", base + "/api/health/x", "/api/health"} {
		if rec := e.do(http.MethodGet, target, ""); rec.Code == http.StatusOK {
			t.Errorf("%s answered without a session", target)
		}
	}
	// without a sign-in and without a base path
	h := newLocal(t, &fakeReader{})
	if rec := get(t, h, "evil.example", "/api/health"); rec.Code != http.StatusOK {
		t.Errorf("the page without a sign-in: %d", rec.Code)
	}
}
