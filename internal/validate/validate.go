// Package validate is the single gate for user input (ADR 0006).
package validate

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/distribution/reference"
)

const (
	LENGTH_APP_NAME_MAXIMUM     = 40
	LENGTH_DOMAIN_MAXIMUM       = 253
	LENGTH_DOMAIN_LABEL_MAXIMUM = 63
	LENGTH_ENV_KEY_MAXIMUM      = 128
	LENGTH_ENV_VALUE_MAXIMUM    = 32 << 10
	LENGTH_HEALTH_PATH_MAXIMUM  = 256
	LENGTH_IMAGE_MAXIMUM        = 512

	PORT_MINIMUM = 1
	PORT_MAXIMUM = 65535

	COUNT_DOMAIN_LABELS_MINIMUM = 2
	DOMAIN_LOCALHOST            = "localhost"
)

var (
	dnsLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	envKeyRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	pathRe     = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@/%-]*$`)
)

// App names end up in container names and URLs, hence the DNS-label shape.
func AppName(s string) error {
	if len(s) > LENGTH_APP_NAME_MAXIMUM || !dnsLabelRe.MatchString(s) {
		return fmt.Errorf("app name must be 1-%d chars of a-z, 0-9 and '-', not starting or ending with '-'", LENGTH_APP_NAME_MAXIMUM)
	}
	return nil
}

func Domain(s string) error {
	if len(s) == 0 || len(s) > LENGTH_DOMAIN_MAXIMUM {
		return fmt.Errorf("domain must be 1-%d characters", LENGTH_DOMAIN_MAXIMUM)
	}
	if s != strings.ToLower(s) {
		return errors.New("domain must be lowercase")
	}
	labels := strings.Split(s, ".")
	if len(labels) < COUNT_DOMAIN_LABELS_MINIMUM && s != DOMAIN_LOCALHOST {
		return errors.New("domain must be a fully-qualified hostname, e.g. app.example.com")
	}
	for _, l := range labels {
		if len(l) > LENGTH_DOMAIN_LABEL_MAXIMUM || !dnsLabelRe.MatchString(l) {
			return fmt.Errorf("invalid domain label %q", l)
		}
	}
	return nil
}

func Port(p int) error {
	if p < PORT_MINIMUM || p > PORT_MAXIMUM {
		return fmt.Errorf("port must be between %d and %d", PORT_MINIMUM, PORT_MAXIMUM)
	}
	return nil
}

// An empty health path disables the HTTP health check.
func HealthPath(s string) error {
	if s == "" {
		return nil
	}
	if len(s) > LENGTH_HEALTH_PATH_MAXIMUM || !pathRe.MatchString(s) {
		return errors.New("health path must start with '/' and contain only URL path characters")
	}
	return nil
}

func EnvKey(s string) error {
	if len(s) > LENGTH_ENV_KEY_MAXIMUM || !envKeyRe.MatchString(s) {
		return fmt.Errorf("invalid env var name %q", s)
	}
	return nil
}

func EnvValue(s string) error {
	if strings.ContainsRune(s, 0) {
		return errors.New("env var value must not contain NUL bytes")
	}
	if len(s) > LENGTH_ENV_VALUE_MAXIMUM {
		return fmt.Errorf("env var value must be at most %d bytes", LENGTH_ENV_VALUE_MAXIMUM)
	}
	return nil
}

// Returns the normalised reference, e.g. "nginx" -> "docker.io/library/nginx:latest".
func Image(s string) (string, error) {
	if s == "" {
		return "", errors.New("image is required")
	}
	if len(s) > LENGTH_IMAGE_MAXIMUM {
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
