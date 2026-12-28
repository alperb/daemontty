package config

import (
	"context"
	"testing"
	"time"

	"github.com/urfave/cli/v3"
)

func parse(t *testing.T, args ...string) *Config {
	t.Helper()
	var got *Config
	cmd := &cli.Command{Name: "serve", Flags: ServeFlags(), Action: func(_ context.Context, c *cli.Command) error {
		got = FromCommand(c)
		return nil
	}}
	if err := cmd.Run(context.Background(), append([]string{"serve"}, args...)); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEnvNameMatchesFlag(t *testing.T) {
	if got := envName(FLAG_DURATION_DEPLOY_TIMEOUT); got != "DTY_DURATION_DEPLOY_TIMEOUT" {
		t.Fatalf("envName = %q", got)
	}
}

func TestDefaultsEnvAndFlagPrecedence(t *testing.T) {
	c := parse(t)
	if c.PathDataDir != DEFAULT_PATH_DATA_DIR || c.HostListen != DEFAULT_HOST_LISTEN || c.DurationDeployTimeout != DEFAULT_DURATION_DEPLOY {
		t.Fatalf("defaults: %+v", c)
	}
	t.Setenv("DTY_DOMAIN_ADMIN", "env.example.com")
	t.Setenv("DTY_DURATION_DEPLOY_TIMEOUT", "3m")
	c = parse(t)
	if c.DomainAdmin != "env.example.com" || c.DurationDeployTimeout != 3*time.Minute {
		t.Fatalf("env: %+v", c)
	}
	c = parse(t, "--domain-admin", "flag.example.com")
	if c.DomainAdmin != "flag.example.com" {
		t.Fatalf("flag must win over env: %+v", c)
	}
}

func TestMalformedEnvDurationIsAnError(t *testing.T) {
	t.Setenv("DTY_DURATION_DEPLOY_TIMEOUT", "ten minutes")
	cmd := &cli.Command{Name: "serve", Flags: ServeFlags(), Action: func(context.Context, *cli.Command) error { return nil }}
	if err := cmd.Run(context.Background(), []string{"serve"}); err == nil {
		t.Fatal("malformed duration accepted")
	}
}

func TestValidateServe(t *testing.T) {
	ok := Config{DomainAdmin: "deploy.example.com", PathDockerSocket: DEFAULT_PATH_DOCKER_SOCKET, DurationDeployTimeout: DEFAULT_DURATION_DEPLOY}
	if err := ok.ValidateServe(); err != nil {
		t.Fatal(err)
	}
	bad := []Config{
		{PathDockerSocket: DEFAULT_PATH_DOCKER_SOCKET, DurationDeployTimeout: DEFAULT_DURATION_DEPLOY},
		{DomainAdmin: "deploy.example.com", PathDockerSocket: "docker.sock", DurationDeployTimeout: DEFAULT_DURATION_DEPLOY},
		{DomainAdmin: "deploy.example.com", PathDockerSocket: DEFAULT_PATH_DOCKER_SOCKET, DurationDeployTimeout: time.Second},
	}
	for i, c := range bad {
		if c.ValidateServe() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
