package gitops

import (
	"context"
	"strings"
	"testing"
)

func TestHostFromRemoteURL(t *testing.T) {
	cases := [][2]string{
		{"https://github.com/org/repo.git", "github.com"},
		{"http://Gitea.Example.com:3000/org/repo", "gitea.example.com"},
		{"https://user:tok@gitea.example.com/org/repo", "gitea.example.com"},
		{"ssh://git@gitea.example.com:2222/org/repo.git", "gitea.example.com"},
		{"git://example.org/org/repo.git", "example.org"},
		{"git@gitea.example.com:org/repo.git", "gitea.example.com"},
		{"git@my-gitea:org/repo", "my-gitea"},
		{"", ""},
		{"not-a-url", ""},
	}
	for _, c := range cases {
		if got := hostFromRemoteURL(c[0]); got != c[1] {
			t.Fatalf("hostFromRemoteURL(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestResolvePRProvider(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	mustGit(t, repo, "config", "core.autocrlf", "false")

	for _, p := range []string{"gh", "tea", "none"} {
		got, err := ResolvePRProvider(ctx, repo, p, nil)
		if err != nil || got != p {
			t.Fatalf("explicit %q: got %q, %v", p, got, err)
		}
	}

	if _, err := ResolvePRProvider(ctx, repo, "auto", nil); err == nil {
		t.Fatalf("expected error for auto without origin")
	}

	hosts := []string{"https://Gitea.Example.com:3000/", "other.example.com"}
	cases := []struct {
		origin, want string
		wantErr      bool
	}{
		{"https://github.com/org/repo.git", "gh", false},
		{"git@GitHub.com:org/repo.git", "gh", false},
		{"git@gitea.example.com:org/repo.git", "tea", false},
		{"ssh://git@gitea.example.com:2222/org/repo.git", "tea", false},
		{"https://www.github.com/org/repo.git", "", true},
		{"https://unknown.example.net/org/repo.git", "", true},
	}
	for i, c := range cases {
		if i == 0 {
			mustGit(t, repo, "remote", "add", "origin", c.origin)
		} else {
			mustGit(t, repo, "remote", "set-url", "origin", c.origin)
		}
		got, err := ResolvePRProvider(ctx, repo, "auto", hosts)
		if c.wantErr {
			if err == nil || !strings.Contains(err.Error(), "is not listed in delivery.gitea_hosts") {
				t.Fatalf("origin %q: expected gitea_hosts error, got %q, %v", c.origin, got, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Fatalf("origin %q: got %q, %v; want %q", c.origin, got, err, c.want)
		}
	}
}

func TestCheckPRBinary(t *testing.T) {
	if p, err := CheckPRBinary("none", "whatever"); p != "" || err != nil {
		t.Fatalf("none: got %q, %v", p, err)
	}
	fake := writeFakeGH(t, "https://x/y")
	if p, err := CheckPRBinary("gh", fake); err != nil || p == "" {
		t.Fatalf("found: got %q, %v", p, err)
	}
	_, err := CheckPRBinary("tea", "bitrail-definitely-missing-binary")
	if err == nil || !strings.Contains(err.Error(), "delivery.tea_binary") {
		t.Fatalf("expected actionable error, got %v", err)
	}
}
