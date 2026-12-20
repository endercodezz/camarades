package postgres

import (
	"context"
	"embed"
	"fmt"
	"net"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

type DB struct{ *pgxpool.Pool }

func New(ctx context.Context, password string) (*DB, error) {
	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	ssl := os.Getenv("POSTGRES_SSL")
	if ssl == "" {
		ssl = "disable"
	}
	u := url.URL{Scheme: "postgres", Host: net.JoinHostPort(host, "5432"), User: url.UserPassword("camarades", password), Path: "/camarades", RawQuery: url.Values{"sslmode": {ssl}, "timezone": {"UTC"}}.Encode()}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		return nil, err
	}
	db := &DB{pool}
	if err = db.WithinTransaction(ctx, migrate); err != nil {
		pool.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) WithinTransaction(ctx context.Context, run func(pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func migrate(tx pgx.Tx) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(624720); CREATE TABLE IF NOT EXISTS camarades_migrations(name text PRIMARY KEY)"); err != nil {
		return err
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, f := range files {
		tag, err := tx.Exec(ctx, "INSERT INTO camarades_migrations VALUES($1) ON CONFLICT DO NOTHING", f.Name())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		sql, err := migrations.ReadFile("migrations/" + f.Name())
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migration %s: %w", f.Name(), err)
		}
	}
	return nil
}
