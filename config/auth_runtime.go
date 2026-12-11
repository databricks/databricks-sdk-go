package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/databricks/databricks-sdk-go/config/credentials"
	"github.com/databricks/databricks-sdk-go/logger"
)

// runtimeProcDir is where the Databricks Runtime workspace filesystem serves
// the credentials of the notebook command that started the calling process.
// It resolves "self" to that command through the caller's parent processes,
// so it works from %sh and from any subprocess of a notebook cell.
const runtimeProcDir = "/Workspace/.proc/self"

// RuntimeCredentials authenticates as the user running the current notebook
// command on Databricks compute, like the "runtime" auth type of the Python
// SDK. Python reads the notebook context from the REPL, which only code in the
// notebook's Python process can do. Go programs run as subprocesses, such as
// the Databricks CLI in %sh, so this reads the same credential from the
// workspace filesystem instead, as the Git credential helper on Databricks
// compute does.
//
// It applies only when DATABRICKS_RUNTIME_VERSION is set and the workspace
// filesystem returns a token. It never sends that token to another workspace:
// if Host is set to a different workspace, it declines.
//
// On serverless compute the workspace filesystem reports a local proxy as the
// host. Requests then go to the workspace URL that the proxy's
// /.well-known/databricks-config names, as the Python SDK's do, so that Host
// matches the workspace a bundle or profile names.
type RuntimeCredentials struct {
	// procDir overrides runtimeProcDir in tests.
	procDir string
}

func (c RuntimeCredentials) Name() string {
	return "runtime"
}

func (c RuntimeCredentials) Configure(ctx context.Context, cfg *Config) (credentials.CredentialsProvider, error) {
	if err := unsupportedGroupRoleAssumption(cfg, c.Name()); err != nil {
		return nil, err
	}
	if getenv("DATABRICKS_RUNTIME_VERSION") == "" {
		return nil, nil
	}
	dir := c.procDir
	if dir == "" {
		dir = runtimeProcDir
	}
	procHost, err := readRuntimeHost(filepath.Join(dir, "host"))
	if errors.Is(err, fs.ErrNotExist) {
		// No workspace filesystem, or it hides credentials on this compute.
		logger.Debugf(ctx, "runtime auth: %v", err)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tokenPath := filepath.Join(dir, "token")
	if _, err := readRuntimeToken(tokenPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			logger.Debugf(ctx, "runtime auth: %v", err)
			return nil, nil
		}
		return nil, err
	}
	host := runtimeWorkspaceHost(ctx, cfg, procHost)
	switch {
	case cfg.Host == "":
		cfg.Host = host
	case strings.EqualFold(cfg.Host, host) || strings.EqualFold(cfg.Host, procHost):
		// Keep the configured spelling of this workspace's URL.
	default:
		return nil, fmt.Errorf("host %s is not the workspace of this Databricks Runtime (%s)", cfg.Host, host)
	}
	return credentials.CredentialsProviderFn(func(r *http.Request) error {
		// Read on every request: the workspace filesystem replaces the token
		// when it is refreshed, and serves the one for the current command.
		token, err := readRuntimeToken(tokenPath)
		if err != nil {
			return err
		}
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}), nil
}

// runtimeWorkspaceHost returns the workspace URL for procHost. When procHost
// is a loopback proxy, it returns the workspace URL from the proxy's
// /.well-known/databricks-config, and procHost if that has none.
func runtimeWorkspaceHost(ctx context.Context, cfg *Config, procHost string) string {
	u, err := url.Parse(procHost)
	if err != nil {
		return procHost
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return procHost
	}
	meta, err := getHostMetadata(ctx, procHost, cfg.refreshClient)
	if err != nil {
		logger.Debugf(ctx, "runtime auth: using %s: %v", procHost, err)
		return procHost
	}
	oidc, err := url.Parse(meta.OIDCEndpoint)
	if err != nil || oidc.Scheme != "https" || oidc.Hostname() == "" {
		logger.Debugf(ctx, "runtime auth: using %s: no workspace URL in its host metadata", procHost)
		return procHost
	}
	return (&url.URL{Scheme: oidc.Scheme, Host: oidc.Host}).String()
}

// readRuntimeHost returns the workspace URL in the form fixHostIfNeeded
// produces (scheme://host), so it compares equal to a configured Host.
func readRuntimeHost(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	raw := strings.TrimSpace(string(b))
	if raw == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("%s does not contain a workspace URL", path)
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), nil
}

// runtimeTokenFile is the JSON the workspace filesystem serves at
// /Workspace/.proc/self/token.
type runtimeTokenFile struct {
	Status    string `json:"status"`
	ErrorCode string `json:"error_code"`
	Token     string `json:"pat_token"`
}

func readRuntimeToken(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var f runtimeTokenFile
	if err := json.Unmarshal(b, &f); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if f.Status != "success" || f.Token == "" {
		return "", fmt.Errorf("%s: status %q, error code %q", path, f.Status, f.ErrorCode)
	}
	return f.Token, nil
}
