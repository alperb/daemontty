package validate

import "testing"

func TestImage(t *testing.T) {
	good := map[string]string{
		"nginx":                                 "docker.io/library/nginx:latest",
		"registry.gitlab.com/alper/app:abc1234": "registry.gitlab.com/alper/app:abc1234",
		"ghcr.io/o/r:v1.2.3":                    "ghcr.io/o/r:v1.2.3",
		"localhost:5000/app":                    "localhost:5000/app:latest",
		"ghcr.io/o/r@sha256:" + sixtyFourHex:    "ghcr.io/o/r@sha256:" + sixtyFourHex,
	}
	for in, want := range good {
		got, err := Image(in)
		if err != nil || got != want {
			t.Errorf("Image(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", " nginx", "nginx; rm -rf /", "$(id)", "NGINX", "app:tag with space",
		"ghcr.io/o/r:`whoami`", "-v/:/host", "a\nb",
	}
	for _, in := range bad {
		if _, err := Image(in); err == nil {
			t.Errorf("Image(%q) accepted", in)
		}
	}
}

const sixtyFourHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestAppName(t *testing.T) {
	for _, s := range []string{"a", "my-app", "app2"} {
		if AppName(s) != nil {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", "-a", "a-", "My", "a_b", "a.b", "../x", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if AppName(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestDomain(t *testing.T) {
	for _, s := range []string{"app.example.com", "a.b", "app.localhost", "localhost"} {
		if Domain(s) != nil {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", "example", "https://a.com", "a.com:443", "*.a.com", "A.com", "a..com", "a.com/x", "a .com"} {
		if Domain(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestEnv(t *testing.T) {
	for _, s := range []string{"A", "_x", "DATABASE_URL", "a1"} {
		if EnvKey(s) != nil {
			t.Errorf("rejected key %q", s)
		}
	}
	for _, s := range []string{"", "1A", "A-B", "A B", "A=B"} {
		if EnvKey(s) == nil {
			t.Errorf("accepted key %q", s)
		}
	}
	if EnvValue("x\x00y") == nil {
		t.Error("accepted NUL in value")
	}
	if EnvValue("multi\nline = ok") != nil {
		t.Error("rejected multiline value")
	}
}

func TestHealthPath(t *testing.T) {
	for _, s := range []string{"", "/", "/healthz", "/api/health"} {
		if HealthPath(s) != nil {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"healthz", "/a b", "//evil.com\n"} {
		if HealthPath(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
