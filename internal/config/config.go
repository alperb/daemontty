// Package config reads flags with DTY_* env fallbacks so systemd's
// EnvironmentFile can configure the daemon (ADR 0005).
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
	DataDir string
	// Keep on loopback: Caddy terminates TLS for AdminDomain and proxies here.
	Listen           string
	AdminDomain      string
	CaddyAdmin       string
	CaddyListen      string
	ACMEEmail        string
	DockerHost       string
	DeployTimeoutSec int
}

func (c Config) DBPath() string  { return filepath.Join(c.DataDir, "daemontty.db") }
func (c Config) KeyPath() string { return filepath.Join(c.DataDir, "secret.key") }

func env(key, def string) string {
	if v, ok := os.LookupEnv("DTY_" + key); ok {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv("DTY_" + key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func Register(fs *flag.FlagSet) *Config {
	c := &Config{}
	fs.StringVar(&c.DataDir, "data-dir", env("DATA_DIR", "/var/lib/daemontty"), "state directory (database, encryption key) [DTY_DATA_DIR]")
	fs.StringVar(&c.Listen, "listen", env("LISTEN", "127.0.0.1:8080"), "daemon HTTP listen address; keep on loopback behind Caddy [DTY_LISTEN]")
	fs.StringVar(&c.AdminDomain, "admin-domain", env("ADMIN_DOMAIN", ""), "public hostname for the web tty and deploy API, e.g. deploy.example.com [DTY_ADMIN_DOMAIN]")
	fs.StringVar(&c.CaddyAdmin, "caddy-admin", env("CADDY_ADMIN", "http://127.0.0.1:2019"), "Caddy admin API URL [DTY_CADDY_ADMIN]")
	fs.StringVar(&c.CaddyListen, "caddy-listen", env("CADDY_LISTEN", ":443"), "address Caddy's HTTPS server listens on [DTY_CADDY_LISTEN]")
	fs.StringVar(&c.ACMEEmail, "acme-email", env("ACME_EMAIL", ""), "email for Let's Encrypt account (optional) [DTY_ACME_EMAIL]")
	fs.StringVar(&c.DockerHost, "docker-host", env("DOCKER_HOST", ""), "Docker daemon socket (default: DOCKER_HOST or unix socket) [DTY_DOCKER_HOST]")
	fs.IntVar(&c.DeployTimeoutSec, "deploy-timeout", envInt("DEPLOY_TIMEOUT", 600), "maximum seconds for one deploy [DTY_DEPLOY_TIMEOUT]")
	return c
}

func (c Config) ValidateServe() error {
	if c.AdminDomain == "" {
		return errors.New("admin domain is required (--admin-domain or DTY_ADMIN_DOMAIN)")
	}
	if err := validate.Domain(c.AdminDomain); err != nil {
		return err
	}
	if c.DeployTimeoutSec < 10 {
		return errors.New("deploy timeout must be at least 10 seconds")
	}
	return nil
}
