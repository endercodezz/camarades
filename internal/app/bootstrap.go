package app

import (
	"camarades/internal/adapter/postgres"
	"context"
	"crypto/rand"
	"errors"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
	"strings"
)

// LocalAdmin is only reachable by the operator running the server binary.
func LocalAdmin(ctx context.Context, db *postgres.DB, name string, recoverAccess bool) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 160 {
		return "", errors.New("invalid login")
	}
	password := rand.Text()
	salt := make([]byte, 16)
	rand.Read(salt)
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	err := db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		if !recoverAccess {
			if _, err := tx.Exec(ctx, "LOCK TABLE accounts IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `INSERT INTO accounts(name,team_id,role,salt,password_hash)
 SELECT $1,1,'admin',$2,$3 WHERE NOT EXISTS (SELECT 1 FROM accounts WHERE role='admin')`, name, salt, hash)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errors.New("administrator already exists")
			}
			return nil
		}
		var id int
		err := tx.QueryRow(ctx, `UPDATE accounts SET password_hash=$2,salt=$3,enabled=true, failures=0,blocked_until=NULL,
 totp_secret=NULL,totp_step=-1,recovery='{}' WHERE name=$1 AND role='admin' RETURNING id`, name, hash, salt).Scan(&id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE account=$1", id)
		return err
	})
	if err != nil {
		return "", err
	}
	return password, nil
}
