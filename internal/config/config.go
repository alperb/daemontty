// Package config reads flags with DTY_* env fallbacks so systemd's
// EnvironmentFile can configure the daemon (ADRs 0005, 0016).
package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/alperb/daemontty/internal/validate"
)

const (
	PREFIX_ENV = "DTY_"

	NAME_FILE_DATABASE = "daemontty.db"
	NAME_FILE_KEY      = "secret.key"

	DEFAULT_PATH_DATA_DIR      = "/var/lib/daemontty"
	DEFAULT_HOST_LISTEN        = "127.0.0.1:8080"
	DEFAULT_URL_CADDY_ADMIN    = "http://127.0.0.1:2019"
	DEFAULT_HOST_CADDY_LISTEN  = ":443"
	DEFAULT_PATH_DOCKER_SOCKET = "/var/run/docker.sock"
	DEFAULT_DURATION_DEPLOY    = 10 * time.Minute
	MINIMUM_DURATION_DEPLOY    = 10 * time.Second
)

type Config struct {
	PathDataDir string
	// Keep on loopback: Caddy terminates TLS for DomainAdmin and proxies here.
	HostListen            string
	DomainAdmin           string
	URLCaddyAdmin         string
	HostCaddyListen       string
	EmailACME             string
	PathDockerSocket      string
	DurationDeployTimeout time.Duration
}

func (c Config) PathDatabase() string { return filepath.Join(c.PathDataDir, NAME_FILE_DATABASE) }
func (c Config) PathKey() string      { return filepath.Join(c.PathDataDir, NAME_FILE_KEY) }

func env(name, def string) string {
	if v, ok := os.LookupEnv(PREFIX_ENV + name); ok {
		return v
	}
	return def
}

func envDuration(name string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(PREFIX_ENV + name); ok {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func help(text, name string) string { return fmt.Sprintf("%s [%s%s]", text, PREFIX_ENV, name) }

func Register(fs *flag.FlagSet) *Config {
	c := &Config{}
	fs.StringVar(&c.PathDataDir, "path-data-dir", env("PATH_DATA_DIR", DEFAULT_PATH_DATA_DIR),
		help("directory holding the database and encryption key", "PATH_DATA_DIR"))
	fs.StringVar(&c.HostListen, "host-listen", env("HOST_LISTEN", DEFAULT_HOST_LISTEN),
		help("host:port the dtyd HTTP server binds; keep on loopback behind Caddy", "HOST_LISTEN"))
	fs.StringVar(&c.DomainAdmin, "domain-admin", env("DOMAIN_ADMIN", ""),
		help("public domain for the web tty and deploy API, e.g. deploy.example.com", "DOMAIN_ADMIN"))
	fs.StringVar(&c.URLCaddyAdmin, "url-caddy-admin", env("URL_CADDY_ADMIN", DEFAULT_URL_CADDY_ADMIN),
		help("URL of Caddy's admin API", "URL_CADDY_ADMIN"))
	fs.StringVar(&c.HostCaddyListen, "host-caddy-listen", env("HOST_CADDY_LISTEN", DEFAULT_HOST_CADDY_LISTEN),
		help("host:port Caddy's HTTPS server listens on", "HOST_CADDY_LISTEN"))
	fs.StringVar(&c.EmailACME, "email-acme", env("EMAIL_ACME", ""),
		help("email for the Let's Encrypt account (optional)", "EMAIL_ACME"))
	fs.StringVar(&c.PathDockerSocket, "path-docker-socket", env("PATH_DOCKER_SOCKET", DEFAULT_PATH_DOCKER_SOCKET),
		help("path of the Docker engine's unix socket", "PATH_DOCKER_SOCKET"))
	fs.DurationVar(&c.DurationDeployTimeout, "duration-deploy-timeout", envDuration("DURATION_DEPLOY_TIMEOUT", DEFAULT_DURATION_DEPLOY),
		help("maximum duration of one deploy, e.g. 10m", "DURATION_DEPLOY_TIMEOUT"))
	return c
}

func (c Config) ValidateServe() error {
	if c.DomainAdmin == "" {
		return fmt.Errorf("admin domain is required (--domain-admin or %sDOMAIN_ADMIN)", PREFIX_ENV)
	}
	if err := validate.Domain(c.DomainAdmin); err != nil {
		return err
	}
	if !filepath.IsAbs(c.PathDockerSocket) {
		return errors.New("docker socket path must be absolute")
	}
	if c.DurationDeployTimeout < MINIMUM_DURATION_DEPLOY {
		return fmt.Errorf("deploy timeout must be at least %s", MINIMUM_DURATION_DEPLOY)
	}
	return nil
}
