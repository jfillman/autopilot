package triggers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"syscall"
	"testing"
)

func TestErrKindClasses(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
		{io.ErrUnexpectedEOF, "eof"},
		{&url.Error{Op: "Get", URL: "http://h/?token=abc", Err: syscall.ECONNREFUSED}, "connection refused"},
		{&url.Error{Op: "Get", URL: "http://h/?token=abc", Err: syscall.ECONNRESET}, "connection reset"},
		{safef("/v1/runs: HTTP %d", 503), "/v1/runs: HTTP 503"},
		{fmt.Errorf("wrapped: %w", safef("x: eof")), "x: eof"},
		{errors.New("password=hunter2"), "*errors.errorString"}, // any other error is still only its type
	} {
		if got := errKind(tc.err); got != tc.want {
			t.Errorf("errKind(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
