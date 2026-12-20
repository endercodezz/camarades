package main

import (
	"camarades/internal/adapter/postgres"
	"camarades/internal/app"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func secret(name string) string {
	s := os.Getenv(name)
	if s == "" {
		b, err := os.ReadFile("/run/camarades/" + name)
		if err != nil {
			log.Fatal("missing ", name)
		}
		s = strings.TrimSpace(string(b))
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
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	handler := app.New(db, secret("ADMIN_TOKEN"), secret("MASTER_KEY"), os.Getenv("UI_DIR"))
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 90 * time.Second, WriteTimeout: 11 * time.Minute, MaxHeaderBytes: 32768}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Print("Camarades listening on ", addr)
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
