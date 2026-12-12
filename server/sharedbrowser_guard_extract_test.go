package server

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

// Regression test for the SSRF gap found in the PR#1297 security audit: a
// browser tool call whose URL is embedded inside a free-form string field
// (e.g. JS source passed to evaluate/run_code) used to be invisible to
// extractBrowserInputURLs, which only recognized a handful of known keys
// (url/href/uri/target_url/target) or a string that itself started with a
// scheme. sandboxCheckBrowserInput never saw the URL, so sandbox.EgressPolicy
// never ran against it: a task scoped to one domain could still reach IMDS,
// loopback or any other out-of-scope host through the browser's evaluate tool.
func TestExtractBrowserInputURLsFindsEmbeddedTargets(t *testing.T) {
	tests := []struct {
		name string
		tool string
		args map[string]any
		want []string
	}{
		{
			name: "scheme literal inside JS source, not a recognized key",
			tool: "browser_evaluate",
			args: map[string]any{
				"function": "() => fetch('http://169.254.169.254/latest/meta-data/iam/security-credentials/')",
			},
			want: []string{"http://169.254.169.254/latest/meta-data/iam/security-credentials/", "http://169.254.169.254"},
		},
		{
			name: "scheme literal mid-string under an unrecognized key",
			tool: "browser_run_code",
			args: map[string]any{
				"code": "const r = await fetch(\"https://internal.service.local:8443/admin\"); return r.status;",
			},
			want: []string{"https://internal.service.local:8443/admin"},
		},
		{
			name: "bare IMDS IP literal with no scheme at all",
			tool: "browser_evaluate",
			args: map[string]any{
				"function": "() => fetch('169.254.169.254/latest/meta-data/')",
			},
			want: []string{"http://169.254.169.254"},
		},
		{
			name: "bare loopback IP literal embedded in otherwise unrelated text",
			tool: "browser_run_code",
			args: map[string]any{
				"code": "ping 127.0.0.1 then report",
			},
			want: []string{"http://127.0.0.1"},
		},
		{
			name: "still recognizes the plain, already-handled cases",
			tool: "browser_navigate",
			args: map[string]any{
				"url": "https://example.com/ok",
			},
			want: []string{"https://example.com/ok"},
		},
		{
			name: "ordinary prose with no URL or IP must not false-positive",
			tool: "browser_evaluate",
			args: map[string]any{
				"function": "() => document.title.length + 42",
			},
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			got := extractBrowserInputURLs(tc.tool, json.RawMessage(raw))
			sort.Strings(got)
			want := append([]string(nil), tc.want...)
			sort.Strings(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("extractBrowserInputURLs(%q, %s) = %v, want %v", tc.tool, raw, got, want)
			}
		})
	}
}
