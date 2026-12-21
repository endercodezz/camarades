package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/argon2"
)

// hashPool bounds Argon2 memory. Callers wait briefly in a short queue instead
// of failing at once, so a burst of attempts does not starve honest sign-ins.
type hashPool struct {
	slots   chan struct{}
	waiting atomic.Int32
	queue   int32
}

// Panel operations by signed-in users never compete with anonymous sign-ins.
var hashing = &hashPool{slots: make(chan struct{}, 1), queue: 4}
var anonymous = &hashPool{slots: make(chan struct{}, 2), queue: 8}

// hashWait is how long a caller may wait for an Argon2 slot.
const hashWait = 3 * time.Second

// loginsPerMinute is the production sign-in limit per client address.
const loginsPerMinute = 10

func passwordHash(ctx context.Context, w http.ResponseWriter, password string, salt []byte) []byte {
	return hashWith(ctx, hashing, w, password, salt)
}
func hashWith(ctx context.Context, pool *hashPool, w http.ResponseWriter, password string, salt []byte) []byte {
	select {
	case pool.slots <- struct{}{}:
	default:
		if pool.waiting.Add(1) > pool.queue {
			pool.waiting.Add(-1)
			fail(w, 429, "Try again later")
			return nil
		}
		wait, cancel := context.WithTimeout(ctx, hashWait)
		select {
		case pool.slots <- struct{}{}:
		case <-wait.Done():
			cancel()
			pool.waiting.Add(-1)
			fail(w, 429, "Try again later")
			return nil
		}
		cancel()
		pool.waiting.Add(-1)
	}
	defer func() { <-pool.slots }()
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func validPassword(password string) bool {
	return len(password) <= 1024 && utf8.RuneCountInString(password) >= 12
}

func (g *gateway) createAccount(w http.ResponseWriter, r *http.Request, v input) {
	if v.Role == "" {
		v.Role = "user"
	}
	if v.Password != "" || (v.Role != "admin" && v.Role != "user") {
		fail(w, 400, "Choose a role and omit the password")
		return
	}
	v.Password = rand.Text()
	var salt [16]byte
	rand.Read(salt[:])
	hash := passwordHash(r.Context(), w, v.Password, salt[:])
	if hash == nil {
		return
	}
	var id int
	err := g.db.QueryRow(r.Context(), `INSERT INTO accounts(name,team_id,role,salt,password_hash)
 VALUES($1,$2,$3,$4,$5) RETURNING id`, v.Name, v.Team, v.Role, salt[:], hash).Scan(&id)
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 201, map[string]any{"id": id, "password": v.Password})
}

func (g *gateway) login(w http.ResponseWriter, r *http.Request) {
	limit := g.loginLimit
	if limit == 0 {
		limit = loginsPerMinute
	}
	if !g.loginRate.allow(clientIP(r, g.proxy), limit, time.Now()) {
		fail(w, 429, "Too many login attempts")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var v struct{ Name, Password, Code string }
	if !decodeJSON(w, r, &v) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var id int
	var role string
	var sealed, salt, want []byte
	err := g.db.QueryRow(ctx, `SELECT id,role,salt,password_hash,totp_secret FROM accounts
 WHERE name=$1 AND enabled AND (blocked_until IS NULL OR blocked_until<=now())`, strings.TrimSpace(v.Name)).Scan(&id, &role, &salt, &want, &sealed)
	if err != nil {
		salt = make([]byte, 16)
	}
	hash := hashWith(ctx, anonymous, w, v.Password, salt)
	if hash == nil {
		return
	}
	if err != nil || subtle.ConstantTimeCompare(hash, want) != 1 {
		// An anonymous wrong password must never lock out another address.
		fail(w, 401, "Invalid login or password")
		return
	}
	var step int64 = -1
	var backup []byte
	if sealed != nil {
		step, backup = g.proof(id, sealed, strings.TrimSpace(v.Code))
	}
	var b [32]byte
	rand.Read(b[:])
	token := "cm-session-" + hex.EncodeToString(b[:])
	tag, err := g.db.Exec(ctx, `WITH success AS (UPDATE accounts SET failures=0,blocked_until=NULL,totp_step=greatest(totp_step,$5),
 recovery=array_remove(recovery,$6::bytea)
 WHERE id=$1 AND enabled AND password_hash=$3 AND (blocked_until IS NULL OR blocked_until<=now())
 AND totp_secret IS NOT DISTINCT FROM $4
 AND (totp_secret IS NULL OR totp_step<$5 OR $6=ANY(recovery)) RETURNING id)
 INSERT INTO sessions(account,digest,expires) SELECT id,$2,session_deadline(now(),$7) FROM success`, id, digest(token), want, sealed, step, backup, role)
	if err != nil {
		dbError(w, err)
		return
	}
	if tag.RowsAffected() != 1 {
		g.recordFailure(ctx, id, want)
		fail(w, 401, "Invalid login or password")
		return
	}
	send(w, 200, map[string]any{"role": role, "token": token, "twoFactor": sealed != nil})
}

func (g *gateway) recordFailure(ctx context.Context, id int, want []byte) {
	_, _ = g.db.Exec(ctx, `UPDATE accounts SET failures=(failures+1)%5,
 blocked_until=CASE WHEN failures>=4 THEN now()+interval '5 minutes' ELSE blocked_until END
 WHERE id=$1 AND password_hash=$2`, id, want)
}

func (g *gateway) changePassword(w http.ResponseWriter, r *http.Request) {
	token := sessionToken(r)
	if token == "" {
		fail(w, 401, "Sign in again")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var v struct{ CurrentPassword, NewPassword string }
	if !decodeJSON(w, r, &v) {
		return
	}
	if !validPassword(v.NewPassword) || v.NewPassword == v.CurrentPassword {
		fail(w, 400, "Choose a different password (12+ characters, up to 1024 bytes)")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var id int
	var salt, want []byte
	err := g.db.QueryRow(ctx, `SELECT a.id,a.salt,a.password_hash FROM accounts a JOIN sessions s ON s.account=a.id
 WHERE s.digest=$1 AND s.expires>now() AND a.enabled AND (a.blocked_until IS NULL OR a.blocked_until<=now())`, digest(token)).Scan(&id, &salt, &want)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 401, "Sign in again")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	current := passwordHash(ctx, w, v.CurrentPassword, salt)
	if current == nil {
		return
	}
	if subtle.ConstantTimeCompare(current, want) != 1 {
		g.recordFailure(ctx, id, want)
		fail(w, 401, "Incorrect current password")
		return
	}
	var fresh [16]byte
	rand.Read(fresh[:])
	hash := passwordHash(ctx, w, v.NewPassword, fresh[:])
	if hash == nil {
		return
	}
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE accounts SET salt=$2,password_hash=$3,failures=0,blocked_until=NULL
 WHERE id=$1 AND enabled AND password_hash=$4 AND (blocked_until IS NULL OR blocked_until<=now())
 AND EXISTS (SELECT 1 FROM sessions WHERE account=$1 AND digest=$5 AND expires>now())`, id, fresh[:], hash, want, digest(token))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		// A separate statement also sees sessions committed by a login we waited for.
		_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE account=$1", id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 401, "Sign in again")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	w.WriteHeader(204)
}

func sessionToken(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "cm-session-") {
		return ""
	}
	return token
}

// sessionAdmin reports whether the panel session belongs to an enabled
// administrator and whether that administrator has a second factor.
func (g *gateway) sessionAdmin(r *http.Request) (allowed, factor bool) {
	token := sessionToken(r)
	if token == "" {
		return false, false
	}
	err := g.db.QueryRow(r.Context(), `SELECT a.role='admin',a.totp_secret IS NOT NULL FROM sessions s JOIN accounts a ON a.id=s.account
 WHERE s.digest=$1 AND s.expires>now() AND a.enabled`, digest(token)).Scan(&allowed, &factor)
	if err == nil {
		g.touch(r.Context(), token)
	}
	return err == nil && allowed, err == nil && factor
}

// touch moves the idle deadline of an active panel session forward. It writes
// at most once a minute per session and never extends past 12 hours.
func (g *gateway) touch(ctx context.Context, token string) {
	_, _ = g.db.Exec(ctx, `UPDATE sessions s SET expires=session_deadline(s.created,a.role) FROM accounts a
 WHERE a.id=s.account AND s.digest=$1 AND s.expires>now() AND s.expires<session_deadline(s.created,a.role)-interval '1 minute'`, digest(token))
}
func (g *gateway) logout(w http.ResponseWriter, r *http.Request) {
	_, err := g.db.Exec(r.Context(), "DELETE FROM sessions WHERE digest=$1", digest(sessionToken(r)))
	if err != nil {
		dbError(w, err)
		return
	}
	w.WriteHeader(204)
}

func (g *gateway) logoutOthers(w http.ResponseWriter, r *http.Request) {
	token := sessionToken(r)
	if token == "" {
		fail(w, 401, "Sign in again")
		return
	}
	var valid bool
	err := g.db.QueryRow(r.Context(), `WITH current_session AS (
 SELECT s.account FROM sessions s JOIN accounts a ON a.id=s.account
 WHERE s.digest=$1 AND s.expires>now() AND a.enabled
), revoked AS (
 DELETE FROM sessions WHERE account=(SELECT account FROM current_session) AND digest<>$1
) SELECT EXISTS(SELECT FROM current_session)`, digest(token)).Scan(&valid)
	if err != nil {
		dbError(w, err)
		return
	}
	if !valid {
		fail(w, 401, "Sign in again")
		return
	}
	w.WriteHeader(204)
}

func accountID(w http.ResponseWriter, r *http.Request) int {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id < 1 {
		fail(w, 400, "Invalid ID")
		return 0
	}
	return int(id)
}

func (g *gateway) unlockAccount(w http.ResponseWriter, r *http.Request) {
	if id := accountID(w, r); id != 0 {
		g.change(w, r, "UPDATE accounts SET failures=0,blocked_until=NULL WHERE id=$1", id)
	}
}

func (g *gateway) revokeSessions(w http.ResponseWriter, r *http.Request) {
	if id := accountID(w, r); id != 0 {
		g.updateAndRevoke(w, r, id, nil, nil, nil)
	}
}

// editAccount applies one administrator change: a password reset, a new
// password, a role or team, or the enabled flag.
func (g *gateway) editAccount(w http.ResponseWriter, r *http.Request, id int, v input) {
	switch {
	case v.Reset || v.Password != "":
		password := v.Password
		if v.Reset {
			if password != "" {
				fail(w, 400, "Missing or unsupported setting")
				return
			}
			password = rand.Text()
		} else if !validPassword(password) {
			fail(w, 400, "Check role and password length")
			return
		}
		var salt [16]byte
		rand.Read(salt[:])
		hash := passwordHash(r.Context(), w, password, salt[:])
		if hash == nil {
			return
		}
		err := g.applyAccount(r.Context(), id, accountChange{hash: hash, salt: salt[:]})
		if err == nil && v.Reset {
			send(w, 200, map[string]string{"password": password})
			return
		}
		accountResult(w, err)
	case v.Role != "" || v.Team != 0:
		if (v.Role != "" && v.Role != "admin" && v.Role != "user") || v.Team < 0 || v.Enabled != nil {
			fail(w, 400, "Missing or unsupported setting")
			return
		}
		accountResult(w, g.applyAccount(r.Context(), id, accountChange{role: v.Role, team: v.Team}))
	case v.Enabled != nil:
		accountResult(w, g.applyAccount(r.Context(), id, accountChange{enabled: v.Enabled}))
	default:
		fail(w, 400, "Missing or unsupported setting")
	}
}

var (
	lastAdmin     = errors.New("Cannot disable the last active administrator")
	lastAdminRole = errors.New("Cannot remove the role of the last active administrator")
	missingTeam   = errors.New("Team not found")
)

// accountChange is one edit of an account. Empty fields stay unchanged.
type accountChange struct {
	enabled    *bool
	hash, salt []byte
	role       string
	team       int
}

func (g *gateway) updateAndRevoke(w http.ResponseWriter, r *http.Request, id int, enabled *bool, hash, salt []byte) {
	accountResult(w, g.applyAccount(r.Context(), id, accountChange{enabled: enabled, hash: hash, salt: salt}))
}

// applyAccount changes the account and ends its sessions, except after a
// plain team move. API keys follow the account to its new team (migration 009).
func (g *gateway) applyAccount(ctx context.Context, id int, c accountChange) error {
	disable := c.enabled != nil && !*c.enabled
	demote := c.role == "user"
	return g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		if disable || demote {
			// Lock administrators in a stable order before counting them in a fresh snapshot.
			if _, err := tx.Exec(ctx, "SELECT id FROM accounts WHERE role='admin' AND enabled ORDER BY id FOR UPDATE"); err != nil {
				return err
			}
		}
		var onlyAdmin bool
		err := tx.QueryRow(ctx, `SELECT role='admin' AND enabled AND NOT EXISTS
 (SELECT FROM accounts WHERE role='admin' AND enabled AND id<>$1)
 FROM accounts WHERE id=$1 FOR UPDATE`, id).Scan(&onlyAdmin)
		if err != nil {
			return err
		}
		switch {
		case onlyAdmin && disable:
			return lastAdmin
		case onlyAdmin && demote:
			return lastAdminRole
		}
		switch {
		case c.enabled != nil:
			_, err = tx.Exec(ctx, "UPDATE accounts SET enabled=$2 WHERE id=$1", id, *c.enabled)
		case c.hash != nil:
			_, err = tx.Exec(ctx, "UPDATE accounts SET password_hash=$2,salt=$3,failures=0,blocked_until=NULL WHERE id=$1", id, c.hash, c.salt)
		case c.role != "" || c.team != 0:
			var tag pgconn.CommandTag
			tag, err = tx.Exec(ctx, `UPDATE accounts SET role=coalesce(nullif($2,''),role),team_id=coalesce(nullif($3,0),team_id)
 WHERE id=$1 AND ($3=0 OR EXISTS(SELECT FROM team WHERE id=$3))`, id, c.role, c.team)
			if err == nil && tag.RowsAffected() == 0 {
				return missingTeam
			}
		}
		if err != nil || (c.role == "" && c.team != 0) {
			return err
		}
		// A separate statement sees sessions committed by a login we waited for.
		_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE account=$1", id)
		return err
	})
}

func accountResult(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, lastAdmin), errors.Is(err, lastAdminRole):
		fail(w, 409, err.Error())
	case errors.Is(err, missingTeam):
		fail(w, 404, missingTeam.Error())
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 404, "Resource not found")
	case err != nil:
		dbError(w, err)
	default:
		w.WriteHeader(204)
	}
}
