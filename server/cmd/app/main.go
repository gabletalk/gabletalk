// Command app is the single server binary: HTTP API, WebSocket gateway,
// background workers and the embedded web client.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"server/internal/api"
	"server/internal/buildinfo"
	"server/internal/config"
	"server/internal/db"
	"server/internal/storage"
	"server/internal/webui"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	setupLogging()
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve()
	case "migrate":
		err = migrate()
	case "admin":
		err = adminCmd(os.Args[2:])
	case "user":
		err = userCmd(os.Args[2:])
	case "demo":
		err = demoCmd(os.Args[2:])
	case "version":
		fmt.Println(buildinfo.String())
	default:
		c, ok := api.FindCommand(os.Args[1])
		if !ok {
			usage()
			os.Exit(2)
		}
		err = moduleCmd(c, os.Args[2:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: app <command>

  serve                          run the server (applies migrations first)
  migrate                        apply database migrations and exit
  admin create-owner --email X   create the first owner; prints a one-time password
  user purge-messages <user>     delete the text of every message a user sent (legal requests
                                 only); <user> is an email address or a user id
  demo seed                      add fictional members, channels and messages for evaluation
                                 (not for a production workspace; safe to run again)
  version                        print the version`)
	if u := api.CommandUsage(); u != "" {
		fmt.Fprint(os.Stderr, "\nCommands of the modules in this build:\n\n"+u)
	}
}

// moduleCmd runs a command a module registered, on a server set up like serve's (no listener).
func moduleCmd(c api.Command, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL, 4)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := storage.NewLocal(cfg.StorageLocalPath)
	if err != nil {
		return err
	}
	srv := api.New(api.Options{Config: cfg, Pool: pool, Store: store, Version: buildinfo.Version})
	if err := srv.LoadServices(ctx); err != nil { // files go to the storage the owner chose
		return err
	}
	return c.Run(ctx, srv, args, os.Stdout)
}

func setupLogging() {
	lvl := slog.LevelInfo
	switch os.Getenv("LOG_LEVEL") {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})))
}

func migrate() error {
	cfg, err := config.LoadDatabaseOnly()
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		return err
	}
	slog.Info("migrations applied")
	return nil
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := api.EnsureWorkspace(ctx, pool, cfg.WorkspaceName); err != nil {
		return err
	}
	store, err := storage.NewLocal(cfg.StorageLocalPath)
	if err != nil {
		return err
	}
	srv := api.New(api.Options{Config: cfg, Pool: pool, Store: store, Version: buildinfo.Version, WebUI: webui.Handler()})
	if err := srv.LoadServices(ctx); err != nil {
		return err
	}
	srv.Run(ctx)
	hs := &http.Server{Addr: cfg.HTTPAddr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	slog.Info("server started", "addr", cfg.HTTPAddr, "version", buildinfo.Version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func adminCmd(args []string) error {
	if len(args) == 0 || args[0] != "create-owner" {
		usage()
		return errors.New("unknown admin command")
	}
	fs := flag.NewFlagSet("create-owner", flag.ExitOnError)
	email := fs.String("email", "", "owner email address")
	_ = fs.Parse(args[1:])
	cfg, err := config.LoadDatabaseOnly()
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	name := os.Getenv("WORKSPACE_NAME")
	if name == "" {
		name = "Workspace"
	}
	pw, err := api.CreateOwner(ctx, pool, *email, name)
	if err != nil {
		return err
	}
	fmt.Printf("Owner created: %s\nOne-time password (shown once, must be changed at first login):\n\n  %s\n\n", *email, pw)
	return nil
}

func userCmd(args []string) error {
	if len(args) != 2 || args[0] != "purge-messages" {
		usage()
		return errors.New("usage: app user purge-messages <email-or-user-id>")
	}
	cfg, err := config.LoadDatabaseOnly()
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	id, err := api.ResolveUser(ctx, pool, args[1])
	if err != nil {
		return err
	}
	n, err := api.PurgeMessages(ctx, pool, id)
	if err != nil {
		return err
	}
	fmt.Printf("Deleted %d messages.\n", n)
	return nil
}

func demoCmd(args []string) error {
	if len(args) != 1 || args[0] != "seed" {
		usage()
		return errors.New("usage: app demo seed")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL); err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.DatabaseURL, 4)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := storage.NewLocal(cfg.StorageLocalPath)
	if err != nil {
		return err
	}
	srv := api.New(api.Options{Config: cfg, Pool: pool, Store: store, Version: buildinfo.Version})
	if err := srv.LoadServices(ctx); err != nil { // uploads go to the storage the owner chose
		return err
	}
	rep, err := srv.SeedDemo(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Demo data ready: %d new members, %d conversations, %d new messages.\n", rep.Members, rep.Conversations, rep.Messages)
	fmt.Println("Sign in as the owner to look around. The demo members cannot sign in.")
	return nil
}
