package triggers_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfillman/autopilot/gateway/internal/triggers"
)

// lockedBuffer is a log buffer the sweep's goroutine writes while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A failed reconcile sweep logs why it failed (a status, a timeout, a refused connection) and nothing the answer or the
// request carried: not the response body, not the token, not the URL's query.
func TestAFailedSweepLogsAClassNotATypeAndNotASecret(t *testing.T) {
	refused := httptest.NewServer(http.NotFoundHandler())
	refusedURL := refused.URL
	refused.Close() // nothing listens there now

	body := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "leaked-response-body secret-token", http.StatusServiceUnavailable)
	}))
	defer body.Close()

	for _, tc := range []struct{ name, base, want string }{
		{"an HTTP status", body.URL, "/v1/runs: HTTP 503"},
		{"a refused connection", refusedURL, "/v1/runs: connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw := newGW(triage(map[string]string{"subject.content.outcome": "failure"}, 0))
			r := newRig(t, gw, tc.base)
			var buf lockedBuffer
			lg := slog.New(slog.NewTextHandler(&buf, nil))
			b, err := triggers.NewBridge(gw, r.ledger, triggers.BridgeConfig{BaseURL: tc.base, TokenFile: r.tok, AllowHTTP: true,
				Now: func() time.Time { return r.now }}, r.m, lg)
			if err != nil {
				t.Fatal(err)
			}
			rc := triggers.NewReconciler(b, 5*time.Millisecond, 24)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan struct{})
			go func() { rc.Run(ctx); close(done) }()
			deadline := time.Now().Add(time.Second)
			for !strings.Contains(buf.String(), "a reconcile sweep failed") && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
			<-done
			out := buf.String()
			if !strings.Contains(out, "a reconcile sweep failed") || !strings.Contains(out, tc.want) {
				t.Fatalf("want %q in the log: %s", tc.want, out)
			}
			for _, bad := range []string{"errorString", "wrapError", "leaked-response-body", "secret-token", "sinceHours"} {
				if strings.Contains(out, bad) {
					t.Fatalf("the log holds %q: %s", bad, out)
				}
			}
		})
	}
}
