package sandbox

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestExecResponseOverCapIsRejectedNotTruncated verifies the fix for #1191:
// a runner response past the safety cap is rejected with an error, never
// silently read as a truncated-but-"successful" body. A worker's own output
// (lots of control/invalid-UTF-8 bytes, routine for a security-testing
// workload) can encode via JSON several times larger than its raw 2 MiB
// budget (MaxOutputBytes, one stream each); accepting a truncated read here
// previously let worker output corrupt a reused connection's next request.
func TestExecResponseOverCapIsRejectedNotTruncated(t *testing.T) {
	oversized := bytes.Repeat([]byte("a"), 16<<20+2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stdout":"`))
		w.Write(oversized)
		w.Write([]byte(`","exit_code":0}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "t")
	_, err := c.Exec(context.Background(), "1", ExecRequest{Argv: []string{"true"}})
	if err == nil {
		t.Fatal("exec with an oversized response returned no error, want a rejected-as-too-large error")
	}
	if !strings.Contains(err.Error(), "safety cap") {
		t.Fatalf("exec with an oversized response: %v, want a safety-cap error", err)
	}
}

// TestClientDisablesKeepAlives verifies the fix for #1191: the runner client
// never reuses a connection across requests, so an oversized or otherwise
// under-drained response body can never leave stale bytes for a later,
// unrelated request on the same connection to misread as its own response.
func TestClientDisablesKeepAlives(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"docker":true,"workers":0}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	defer srv.Close()

	c := NewClient(srv.URL, "t")
	const calls = 5
	for i := 0; i < calls; i++ {
		if _, err := c.Health(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := conns.Load(); got != calls {
		t.Fatalf("distinct connections = %d, want %d (one per call, no reuse)", got, calls)
	}
}
