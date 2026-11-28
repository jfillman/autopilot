package auth

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A fetch the issuer refuses (EKS answers 403 on <issuer>/jwks.json) is logged with the URL asked and the HTTP status,
// so a wrong URL no longer looks like a bad token; user info and the query stay out of the log.
func TestFailedFetchLogsTheURLAndStatus(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	j, err := NewJWKS(srv.URL+"/id/ABC/jwks.json?secret=hush", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Refresh(context.Background()); err == nil {
		t.Fatal("a 403 fetch reported success")
	}
	log := buf.String()
	for _, want := range []string{"a JWKS fetch failed", "url=" + srv.URL + "/id/ABC/jwks.json", "status=403"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "hush") || strings.Contains(log, "secret") {
		t.Errorf("the query reached the log:\n%s", log)
	}
}

// A transport failure (nothing listening) must not carry the URL's query into the log through the error text.
func TestTransportFailureDoesNotLogTheQuery(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	u := srv.URL + "/keys?secret=hush"
	srv.Close()
	j, err := NewJWKS(u, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Refresh(context.Background()); err == nil {
		t.Fatal("a refused connection reported success")
	}
	if log := buf.String(); strings.Contains(log, "hush") || !strings.Contains(log, "a JWKS fetch failed") {
		t.Errorf("log:\n%s", log)
	}
}

// A redirect whose Location cannot be parsed makes the client quote that Location, query included, in its error.
func TestBadRedirectLocationDoesNotLogTheQuery(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/keys%zz?secret=hush")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	j, err := NewJWKS(srv.URL+"/keys", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Refresh(context.Background()); err == nil {
		t.Fatal("a bad redirect reported success")
	}
	if log := buf.String(); strings.Contains(log, "hush") || !strings.Contains(log, "a JWKS fetch failed") {
		t.Errorf("log:\n%s", log)
	}
}
