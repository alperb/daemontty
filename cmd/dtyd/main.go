package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/term"

	"github.com/alperb/daemontty/internal/api"
	"github.com/alperb/daemontty/internal/caddy"
	"github.com/alperb/daemontty/internal/config"
	"github.com/alperb/daemontty/internal/deploy"
	"github.com/alperb/daemontty/internal/runtime"
	"github.com/alperb/daemontty/internal/secrets"
	"github.com/alperb/daemontty/internal/store"
)

var version = "dev"

const (
	PERMISSION_DIR_DATA    = 0o700
	DURATION_STARTUP_GRACE = 2 * time.Second
	DURATION_STARTUP_POLL  = 250 * time.Millisecond
	DURATION_RECONCILE     = 30 * time.Second
	DURATION_SESSION_PRUNE = time.Hour
	// Deploy requests block until the deploy ends; this leaves time to write the response.
	DURATION_WRITE_MARGIN = time.Minute
	EXIT_ERROR            = 1
	EXIT_USAGE            = 2
)

const usage = `dtyd: the DaemonTTY server

Usage:
  dtyd serve [flags]          run the daemon (see 'dtyd serve -h')
  dtyd set-password [flags]   set the admin password (prompts, or reads one line from stdin)
  dtyd version
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(EXIT_USAGE)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "set-password":
		err = setPassword(os.Args[2:])
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(EXIT_USAGE)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dtyd:", err)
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

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfg := config.Register(fs)
	fs.Parse(args)
	if err := cfg.ValidateServe(); err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	st, err := openStore(cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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
		StartupGrace: DURATION_STARTUP_GRACE, PollInterval: DURATION_STARTUP_POLL,
	}
	go d.ReconcileLoop(ctx, DURATION_RECONCILE)
	go pruneSessions(ctx, st, log)

	srv := &api.Server{
		Store: st, Deployer: d, AdminDomain: cfg.DomainAdmin, Log: log,
		WriteTimeout: d.Timeout + DURATION_WRITE_MARGIN,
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

func setPassword(args []string) error {
	fs := flag.NewFlagSet("set-password", flag.ExitOnError)
	cfg := config.Register(fs)
	fs.Parse(args)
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
	if err := st.SetAdminPassword(context.Background(), hash); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "admin password set; existing sessions were logged out")
	return nil
}
