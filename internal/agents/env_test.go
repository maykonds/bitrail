package agents

import (
	"strings"
	"testing"
)

func TestSanitizeEnvStripsCredentials(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"HOME=/home/dev",
		"ANTHROPIC_API_KEY=sk-ant-keep",
		"AWS_SECRET_ACCESS_KEY=secret",
		"GH_TOKEN=ghp_secret",
		"DATABASE_URL=postgres://user:pass@host/db",
		"pgpassword=lower",
	}
	got := SanitizeEnv(in)
	joined := strings.Join(got, "\n")
	for _, want := range []string{"PATH=/usr/bin", "HOME=/home/dev", "ANTHROPIC_API_KEY=sk-ant-keep"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q to be preserved, got:\n%s", want, joined)
		}
	}
	for _, forbidden := range []string{"AWS_SECRET_ACCESS_KEY", "GH_TOKEN", "DATABASE_URL", "pgpassword"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("expected credential %q to be stripped, got:\n%s", forbidden, joined)
		}
	}
}
