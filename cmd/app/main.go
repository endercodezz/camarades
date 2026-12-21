package main

import (
	"camarades/internal/adapter/postgres"
	"camarades/internal/app"
	"camarades/internal/codex"
	"camarades/internal/release"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// setting reads an optional value from the environment or the secrets volume.
func setting(name string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	b, err := os.ReadFile("/run/camarades/" + name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Print("cannot read ", name)
	}
	return strings.TrimSpace(string(b))
}

func secret(name string) string {
	s := setting(name)
	if s == "" {
		log.Fatal("missing ", name)
	}
	if len(s) < 24 {
		log.Fatal("secret too short: ", name)
	}
	return s
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	db, err := postgres.New(startup, secret("POSTGRES_PASSWORD"))
	cancel()
	if err != nil {
		log.Fatal("database connection or migration failed: ", err)
	}
	defer db.Close()
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	// The static ADMIN_TOKEN was removed: administrators sign in with a password and 2FA.
	if on, _ := strconv.ParseBool(os.Getenv("ADMIN_TOKEN_ENABLED")); on {
		log.Print("ADMIN_TOKEN_ENABLED is ignored: the static admin token was removed. Use an administrator account.")
	}
	var proxy netip.Prefix
	if raw := os.Getenv("TRUSTED_PROXY"); raw != "" {
		proxy, err = netip.ParsePrefix(raw)
		if err != nil || proxy.Bits() == 0 {
			log.Fatal("invalid TRUSTED_PROXY CIDR")
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "doctor" {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		steps, err := app.Doctor(check, db)
		cancel()
		if err != nil {
			log.Fatal("configuration check failed")
		}
		if len(steps) > 0 {
			for _, step := range steps {
				fmt.Fprintln(os.Stderr, step)
			}
			os.Exit(1)
		}
		fmt.Println("Local configuration ready. Upstream access was not tested.")
		return
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 3 || (os.Args[1] != "init-admin" && os.Args[1] != "recover-admin") {
			log.Fatal("usage: camarades [doctor | init-admin LOGIN | recover-admin LOGIN]")
		}
		password, err := app.LocalAdmin(ctx, db, os.Args[2], os.Args[1] == "recover-admin")
		if err != nil {
			log.Fatal("check administrator login and existing accounts")
		}
		fmt.Println(password)
		return
	}
	codex.Clean()
	go app.Cleanup(ctx, db)
	check := true
	if raw, ok := os.LookupEnv("UPDATE_CHECK"); ok && raw != "" {
		check, err = strconv.ParseBool(raw)
		if err != nil {
			log.Fatal("invalid UPDATE_CHECK")
		}
	}
	repo := ""
	if check {
		repo = release.Repository(os.Getenv("UPDATE_REPOSITORY"))
		if repo == "" {
			log.Fatal("invalid UPDATE_REPOSITORY, expected owner/name")
		}
	}
	updates := release.NewChecker(repo)
	go updates.Run(ctx)
	var private []netip.Prefix
	for _, raw := range strings.FieldsFunc(os.Getenv("PROVIDER_ALLOWED_NETWORKS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		network, err := netip.ParsePrefix(raw)
		if err != nil {
			log.Fatal("invalid PROVIDER_ALLOWED_NETWORKS, expected comma-separated CIDRs")
		}
		private = append(private, network.Masked())
	}
	google := app.GoogleOAuth{
		ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		ClientSecret: setting("GOOGLE_CLIENT_SECRET"),
		RedirectURI:  os.Getenv("GOOGLE_REDIRECT_URI"),
	}
	handler := app.New(db, app.Options{Master: secret("MASTER_KEY"), UI: os.Getenv("UI_DIR"), Proxy: proxy, Updates: updates, PrivateProviders: private, Google: google})
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 90 * time.Second, WriteTimeout: 11 * time.Minute, MaxHeaderBytes: 32768}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Print("Camarades ", release.Version(), " listening on ", addr)
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(drain); err != nil {
			log.Print("drain timeout")
			_ = srv.Close()
		}
	}
}
