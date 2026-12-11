package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/google/go-cmp/cmp"
)

const (
	runtimeTestWorkspace = "https://workspace.cloud.databricks.com"
	runtimeTestToken     = `{"status":"success","error_code":"","pat_token":"notebook-token"}`
)

// runtimeTestProxy stands for the serverless proxy that the workspace
// filesystem reports as the host. It serves wellKnown, if not empty, at
// /.well-known/databricks-config.
func runtimeTestProxy(t *testing.T, wellKnown string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/databricks-config" || wellKnown == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(wellKnown))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// writeRuntimeProcDir creates a stand-in for /Workspace/.proc/self holding
// the given files, keyed by name. "{proxy}" in a file stands for proxyURL.
func writeRuntimeProcDir(t *testing.T, proxyURL string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		content = strings.ReplaceAll(content, "{proxy}", proxyURL)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRuntimeCredentials(t *testing.T) {
	type result struct {
		Configured    bool
		Err           bool
		Host          string
		Authorization string
	}
	testCases := []struct {
		name           string
		runtimeVersion string
		noProcDir      bool
		files          map[string]string
		configuredHost string
		// wellKnown is what the proxy serves at /.well-known/databricks-config.
		wellKnown string
		want      result
	}{
		{
			name:  "outside the Databricks Runtime",
			files: map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			want:  result{},
		},
		{
			name:           "no workspace filesystem",
			runtimeVersion: "17.3",
			noProcDir:      true,
			want:           result{},
		},
		{
			name:           "token hidden on this compute",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace},
			want:           result{},
		},
		{
			name:           "host from the workspace filesystem",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": runtimeTestWorkspace + "\n", "token": runtimeTestToken},
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "host without a scheme",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": "workspace.cloud.databricks.com", "token": runtimeTestToken},
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "configured host is this workspace",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			configuredHost: "https://WORKSPACE.cloud.databricks.com",
			want: result{
				Configured:    true,
				Host:          "https://WORKSPACE.cloud.databricks.com",
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy names the workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy, configured host is the workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			configuredHost: runtimeTestWorkspace,
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy, configured host is another workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			configuredHost: "https://other.cloud.databricks.com",
			want: result{
				Err:  true,
				Host: "https://other.cloud.databricks.com",
			},
		},
		{
			name:           "serverless proxy without host metadata",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			want: result{
				Configured:    true,
				Host:          "{proxy}",
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy metadata without an https workspace URL",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"http://workspace.cloud.databricks.com/oidc","host_type":"workspace"}`,
			want: result{
				Configured:    true,
				Host:          "{proxy}",
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "configured host is another workspace",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			configuredHost: "https://other.cloud.databricks.com",
			want: result{
				Err:  true,
				Host: "https://other.cloud.databricks.com",
			},
		},
		{
			name:           "workspace filesystem has no credentials",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": `{"status":"fail","error_code":"CREDENTIALS_MISSING","pat_token":""}`},
			want:           result{Err: true},
		},
		{
			name:           "token file is not JSON",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": "notebook-token"},
			want:           result{Err: true},
		},
		{
			name:           "host file is empty",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": "", "token": runtimeTestToken},
			want:           result{Err: true},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			withMockEnv(t, map[string]string{"DATABRICKS_RUNTIME_VERSION": tc.runtimeVersion})
			proxyURL := runtimeTestProxy(t, tc.wellKnown)
			dir := writeRuntimeProcDir(t, proxyURL, tc.files)
			if tc.noProcDir {
				dir = filepath.Join(dir, "missing")
			}
			cfg := &Config{
				Host:          tc.configuredHost,
				refreshClient: httpclient.NewApiClient(httpclient.ClientConfig{}),
			}
			tc.want.Host = strings.ReplaceAll(tc.want.Host, "{proxy}", proxyURL)

			cp, err := RuntimeCredentials{procDir: dir}.Configure(context.Background(), cfg)

			got := result{Configured: cp != nil, Err: err != nil, Host: cfg.Host}
			if cp != nil {
				req := &http.Request{Header: http.Header{}}
				if err := cp.SetHeaders(req); err != nil {
					t.Fatalf("SetHeaders() = %v, want nil", err)
				}
				got.Authorization = req.Header.Get("Authorization")
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("Configure() mismatch (-want +got), error %v:\n%s", err, diff)
			}
		})
	}
}

// The workspace filesystem replaces the token when it refreshes it, so a
// long-running process must pick up the new one on its next request.
func TestRuntimeCredentials_ReadsTokenOnEveryRequest(t *testing.T) {
	withMockEnv(t, map[string]string{"DATABRICKS_RUNTIME_VERSION": "17.3"})
	dir := writeRuntimeProcDir(t, "", map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken})
	cp, err := RuntimeCredentials{procDir: dir}.Configure(context.Background(), &Config{})
	if err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
	refreshed := `{"status":"success","error_code":"","pat_token":"refreshed-token"}`
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(refreshed), 0o600); err != nil {
		t.Fatal(err)
	}

	req := &http.Request{Header: http.Header{}}
	if err := cp.SetHeaders(req); err != nil {
		t.Fatalf("SetHeaders() = %v, want nil", err)
	}

	if got, want := req.Header.Get("Authorization"), "Bearer refreshed-token"; got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
}
