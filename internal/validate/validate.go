// Package validate is the single gate for user input (ADR 0006).
package validate

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/distribution/reference"
)

var (
	appNameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	envKeyRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	labelRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	pathRe    = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@/%-]{0,255}$`)
)

// App names end up in container names and URLs, hence the DNS-label shape.
func AppName(s string) error {
	if !appNameRe.MatchString(s) {
		return errors.New("app name must be 1-40 chars of a-z, 0-9 and '-', not starting or ending with '-'")
	}
	return nil
}

func Domain(s string) error {
	if len(s) == 0 || len(s) > 253 {
		return errors.New("domain must be 1-253 characters")
	}
	if s != strings.ToLower(s) {
		return errors.New("domain must be lowercase")
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 && s != "localhost" {
		return errors.New("domain must be a fully-qualified hostname, e.g. app.example.com")
	}
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return fmt.Errorf("invalid domain label %q", l)
		}
	}
	return nil
}

func Port(p int) error {
	if p < 1 || p > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	return nil
}

// An empty health path disables the HTTP health check.
func HealthPath(s string) error {
	if s == "" {
		return nil
	}
	if !pathRe.MatchString(s) {
		return errors.New("health path must start with '/' and contain only URL path characters")
	}
	return nil
}

func EnvKey(s string) error {
	if !envKeyRe.MatchString(s) {
		return fmt.Errorf("invalid env var name %q", s)
	}
	return nil
}

func EnvValue(s string) error {
	if strings.ContainsRune(s, 0) {
		return errors.New("env var value must not contain NUL bytes")
	}
	if len(s) > 32<<10 {
		return errors.New("env var value must be at most 32 KiB")
	}
	return nil
}

// Returns the normalised reference, e.g. "nginx" -> "docker.io/library/nginx:latest".
func Image(s string) (string, error) {
	if s == "" {
		return "", errors.New("image is required")
	}
	if len(s) > 512 {
		return "", errors.New("image reference too long")
	}
	if strings.TrimSpace(s) != s {
		return "", errors.New("image reference must not contain whitespace")
	}
	named, err := reference.ParseNormalizedNamed(s)
	if err != nil {
		return "", fmt.Errorf("invalid image reference: %w", err)
	}
	return reference.TagNameOnly(named).String(), nil
}
