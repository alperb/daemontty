package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"

	"github.com/alperb/daemontty/internal/api"
	"github.com/alperb/daemontty/internal/caddy"
	"github.com/alperb/daemontty/internal/config"
	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/health"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
)

var version = "dev"

const (
	PERMISSION_DIR_DATA    = 0o700
	DURATION_RECONCILE     = 30 * time.Second
	DURATION_SESSION_PRUNE = time.Hour
	// Deploy requests block until the deploy ends; this leaves time to write the response.
	DURATION_WRITE_MARGIN = time.Minute
	EXIT_ERROR            = 1
)

func newCommand() *cli.Command {
	return &cli.Command{
		Name:            "dtyd",
		Usage:           "the daemontty server",
		Version:         version,
		HideHelpCommand: true,
		// Returning errors to main instead of letting urfave/cli call os.Exit
		// keeps exit codes in one place.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Commands: []*cli.Command{
			{
				Name:   "serve",
				Usage:  "run the daemon",
				Flags:  config.ServeFlags(),
				Action: serve,
			},
			{
				Name:   "set-password",
				Usage:  "set the admin password (prompts on a terminal, otherwise reads one line from stdin)",
				Flags:  []cli.Flag{config.FlagPathDataDir()},
				Action: setPassword,
			},
		},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := newCommand().Run(ctx, os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "dtyd:", err)
		stop()
		os.Exit(EXIT_ERROR)
	}
}

func openStore(cfg *config.Config) (*store.Store, error) {
	if err := os.MkdirAll(cfg.PathDataDir, PERMISSION_DIR_DATA); err != nil {
		return nil, err
	}
	key, err := secrets.LoadOrCreateKey(cfg.PathKey())
	if err != nil {
		return nil, fmt.Errorf("encryption key: %w", err)
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		return nil, err
	}
	return store.Open(cfg.PathDatabase(), box)
}

func serve(ctx context.Context, cmd *cli.Command) error {
	cfg := config.FromCommand(cmd)
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()

	// Refusing to start beats serving a login page nobody can pass, and there
	// is deliberately no web-based first-run setup (ADR 0022).
	if _, err := st.AdminPasswordHash(ctx); errors.Is(err, store.ErrNotFound) {
		return errors.New("no admin password set; run 'dtyd set-password' first")
	} else if err != nil {
		return err
	}
	if err := st.MarkInterruptedDeploys(ctx); err != nil {
		return err
	}

	docker, err := runtime.NewDocker(cfg.PathDockerSocket)
	if err != nil {
		return err
	}
	defer docker.Close()
	if err := docker.Ping(ctx); err != nil {
		return fmt.Errorf("docker: %w", err)
	}

	d := &deploy.Deployer{
		Store: st, RT: docker, Proxy: caddy.NewClient(cfg.URLCaddyAdmin),
		Caddy:   caddy.Options{Listen: cfg.HostCaddyListen, ACMEEmail: cfg.EmailACME},
		Timeout: cfg.DurationDeployTimeout, Log: log,
		AdminDomain: cfg.DomainAdmin, AdminUpstream: cfg.HostListen,
		Health: health.NewHTTP(), HealthTimeout: cfg.DurationHealthTimeout, HealthInterval: cfg.DurationHealthInterval,
		CountImagesKept: cfg.CountImagesKept,
	}
	// Before serving, so no deploy can be in flight while orphans are swept.
	if n, err := d.SweepOrphans(ctx); err != nil {
		log.Warn("sweep orphaned containers", "err", err)
	} else if n > 0 {
		log.Info("swept orphaned containers", "removed", n)
	}
	if _, err := d.PruneImages(ctx); err != nil {
		log.Warn("prune images", "err", err)
	}
	go d.ReconcileLoop(ctx, DURATION_RECONCILE)
	go pruneSessions(ctx, st, log)

	srv := &api.Server{
		Store: st, Deployer: d, AdminDomain: cfg.DomainAdmin, Log: log,
		WriteTimeout: d.Timeout + DURATION_WRITE_MARGIN, EnableShell: cfg.EnableWebShell,
	}
	log.Info("dtyd starting", "version", version, "listen", cfg.HostListen, "admin", "https://"+cfg.DomainAdmin)
	err = srv.App().Listen(cfg.HostListen, fiber.ListenConfig{DisableStartupMessage: true, GracefulContext: ctx})
	log.Info("waiting for in-flight deploys")
	d.Wait()
	return err
}

func pruneSessions(ctx context.Context, st *store.Store, log *slog.Logger) {
	t := time.NewTicker(DURATION_SESSION_PRUNE)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := st.PruneSessions(ctx); err != nil {
				log.Warn("prune sessions", "err", err)
			}
		}
	}
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "New admin password: ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	return string(a), nil
}

func setPassword(ctx context.Context, cmd *cli.Command) error {
	cfg := &config.Config{PathDataDir: cmd.String(config.FLAG_PATH_DATA_DIR)}
	pw, err := readPassword()
	if err != nil {
		return err
	}
	hash, err := secrets.HashPassword(pw)
	if err != nil {
		return err
	}
	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.SetAdminPassword(ctx, hash); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "admin password set; existing sessions were logged out")
	return nil
}
