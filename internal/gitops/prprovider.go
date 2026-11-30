package gitops

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

// OriginHost returns the lowercase hostname of the `origin` remote (port and userinfo stripped).
func OriginHost(ctx context.Context, repoDir string) (string, error) {
	out, err := runGit(ctx, repoDir, "remote", "get-url", "origin")
	if err != nil {
		return "", fmt.Errorf("get origin remote url: %w", err)
	}
	host := hostFromRemoteURL(out)
	if host == "" {
		return "", fmt.Errorf("cannot parse host from origin url %q", strings.TrimSpace(out))
	}
	return host, nil
}

// hostFromRemoteURL extracts the lowercase host from URL-style and scp-like git remotes.
func hostFromRemoteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}
	// scp-like: [user@]host:path
	rest := raw
	if i := strings.LastIndex(rest[:strings.Index(rest+":", ":")], "@"); i >= 0 {
		rest = rest[i+1:]
	}
	i := strings.Index(rest, ":")
	if i <= 0 {
		return ""
	}
	return strings.ToLower(strings.Trim(rest[:i], "[]"))
}

// ResolvePRProvider maps a configured provider to a concrete one (gh | tea | none).
// "auto" is resolved from the origin host.
func ResolvePRProvider(ctx context.Context, repoDir, provider string, giteaHosts []string) (string, error) {
	if provider != "auto" {
		return provider, nil
	}
	host, err := OriginHost(ctx, repoDir)
	if err != nil {
		return "", fmt.Errorf("pr_provider auto: %w", err)
	}
	if host == "github.com" {
		return "gh", nil
	}
	for _, entry := range giteaHosts {
		e := strings.TrimSpace(entry)
		if e == "" {
			continue
		}
		var eh string
		if strings.Contains(e, "://") {
			eh = hostFromRemoteURL(e)
		} else {
			eh = hostFromRemoteURL("https://" + e)
		}
		if eh != "" && eh == host {
			return "tea", nil
		}
	}
	return "", fmt.Errorf("pr_provider auto: origin host %q is not github.com and is not listed in delivery.gitea_hosts; set pr_provider (gh|tea|none) for the project", host)
}

// CheckPRBinary verifies the CLI required by provider is installed and returns its resolved path.
func CheckPRBinary(provider, binary string) (string, error) {
	if provider != "gh" && provider != "tea" {
		return "", nil
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		return "", fmt.Errorf("%s CLI not found (%q): install it or set delivery.%s_binary", provider, binary, provider)
	}
	return path, nil
}
