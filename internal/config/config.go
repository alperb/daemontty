// Package config loads daemon settings from flags, falling back to
// DAEMONTTY_* environment variables (which the systemd unit sets through an
// EnvironmentFile). No config-file format dependency is needed.
package config

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strconv"

	"github.com/alperb/daemontty/internal/validate"
)

type Config struct {
	// DataDir holds the SQLite database and the encryption key.
	DataDir string
	// Listen is where the daemon's HTTP server binds. Keep it on loopback:
	// Caddy terminates TLS on AdminDomain and proxies here.
	Listen string
	// AdminDomain is the public hostname for the web tty and the deploy API.
	AdminDomain string
	// CaddyAdmin is Caddy's admin API endpoint.
	CaddyAdmin string
	// CaddyListen is the address Caddy's HTTPS server listens on.
	CaddyListen string
	// ACMEEmail is passed to Let's Encrypt (optional, recommended).
	ACMEEmail string
	// DockerHost overrides the Docker socket (empty = DOCKER_HOST or default).
	DockerHost string
	// DeployTimeoutSec bounds a single deploy (pull + start + switch).
	DeployTimeoutSec int
}

func (c Config) DBPath() string  { return filepath.Join(c.DataDir, "daemontty.db") }
func (c Config) KeyPath() string { return filepath.Join(c.DataDir, "secret.key") }

func env(key, def string) string {
	if v, ok := os.LookupEnv("DAEMONTTY_" + key); ok {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv("DAEMONTTY_" + key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// Register binds the config fields to fs with env-var defaults.
func Register(fs *flag.FlagSet) *Config {
	c := &Config{}
	fs.StringVar(&c.DataDir, "data-dir", env("DATA_DIR", "/var/lib/daemontty"), "state directory (database, encryption key) [DAEMONTTY_DATA_DIR]")
	fs.StringVar(&c.Listen, "listen", env("LISTEN", "127.0.0.1:8080"), "daemon HTTP listen address; keep on loopback behind Caddy [DAEMONTTY_LISTEN]")
	fs.StringVar(&c.AdminDomain, "admin-domain", env("ADMIN_DOMAIN", ""), "public hostname for the web tty and deploy API, e.g. deploy.example.com [DAEMONTTY_ADMIN_DOMAIN]")
	fs.StringVar(&c.CaddyAdmin, "caddy-admin", env("CADDY_ADMIN", "http://127.0.0.1:2019"), "Caddy admin API URL [DAEMONTTY_CADDY_ADMIN]")
	fs.StringVar(&c.CaddyListen, "caddy-listen", env("CADDY_LISTEN", ":443"), "address Caddy's HTTPS server listens on [DAEMONTTY_CADDY_LISTEN]")
	fs.StringVar(&c.ACMEEmail, "acme-email", env("ACME_EMAIL", ""), "email for Let's Encrypt account (optional) [DAEMONTTY_ACME_EMAIL]")
	fs.StringVar(&c.DockerHost, "docker-host", env("DOCKER_HOST", ""), "Docker daemon socket (default: DOCKER_HOST or unix socket) [DAEMONTTY_DOCKER_HOST]")
	fs.IntVar(&c.DeployTimeoutSec, "deploy-timeout", envInt("DEPLOY_TIMEOUT", 600), "maximum seconds for one deploy [DAEMONTTY_DEPLOY_TIMEOUT]")
	return c
}

// ValidateServe checks the settings needed to run the daemon.
func (c Config) ValidateServe() error {
	if c.AdminDomain == "" {
		return errors.New("admin domain is required (--admin-domain or DAEMONTTY_ADMIN_DOMAIN)")
	}
	if err := validate.Domain(c.AdminDomain); err != nil {
		return err
	}
	if c.DeployTimeoutSec < 10 {
		return errors.New("deploy timeout must be at least 10 seconds")
	}
	return nil
}
