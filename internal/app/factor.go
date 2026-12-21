package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func factorContext(id int) []byte { return []byte("totp:" + strconv.Itoa(id)) }

func totpURI(name, secret string) string {
	label := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	return "otpauth://totp/Camarades:" + label + "?secret=" + url.QueryEscape(secret) + "&issuer=Camarades&algorithm=SHA1&digits=6&period=30"
}

// hotp computes a six-digit RFC 4226 code; TOTP uses the time step as counter.
func hotp(secret []byte, counter uint64) string {
	mac := hmac.New(sha1.New, secret)
	_ = binary.Write(mac, binary.BigEndian, counter)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[offset:])&0x7fffffff%1000000)
}

// The UPDATE that grants access consumes the counter or recovery digest atomically.
func (g *gateway) proof(id int, sealed []byte, code string) (int64, []byte) {
	if len(code) != 6 {
		return -1, digest(code)
	}
	key, err := g.vault.Open(nil, nil, sealed, factorContext(id))
	if err != nil {
		return -1, nil
	}
	secret, err := base32.StdEncoding.DecodeString(string(key))
	if err != nil {
		return -1, nil
	}
	now := time.Now().Unix() / 30
	for _, step := range []int64{now, now - 1, now + 1} {
		if subtle.ConstantTimeCompare([]byte(code), []byte(hotp(secret, uint64(step)))) == 1 {
			return step, nil
		}
	}
	return -1, nil
}

func (g *gateway) factor(w http.ResponseWriter, r *http.Request) {
	token := sessionToken(r)
	if token == "" {
		fail(w, 401, "Sign in again")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	session := digest(token)
	var id int
	var name string
	var salt, want, active, pending []byte
	err := g.db.QueryRow(ctx, `SELECT a.id,a.name,a.salt,a.password_hash,a.totp_secret,
 CASE WHEN s.pending_until>now() THEN s.pending_secret END
 FROM sessions s JOIN accounts a ON a.id=s.account
 WHERE s.digest=$1 AND s.expires>now() AND a.enabled AND (a.blocked_until IS NULL OR a.blocked_until<=now())`, session).Scan(&id, &name, &salt, &want, &active, &pending)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 401, "Sign in again")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	action := r.PathValue("action")
	if action == "setup" && active == nil {
		key := make([]byte, 20)
		rand.Read(key)
		secret := base32.StdEncoding.EncodeToString(key)
		sealed := g.vault.Seal(nil, nil, []byte(secret), factorContext(id))
		var until time.Time
		err := g.db.QueryRow(ctx, `UPDATE sessions SET pending_secret=$2,pending_until=now()+interval '10 minutes'
 WHERE digest=$1 AND expires>now() RETURNING pending_until`, session, sealed).Scan(&until)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 401, "Sign in again")
			return
		}
		if err != nil {
			dbError(w, err)
			return
		}
		send(w, 200, map[string]any{"secret": secret, "uri": totpURI(name, secret), "pendingUntil": until})
		return
	}
	enable := action == "enable" && active == nil && pending != nil
	if !enable && !(action == "disable" && active != nil) {
		fail(w, 409, "Check two-factor settings")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var v struct{ Password, Code string }
	if !decodeJSON(w, r, &v) {
		return
	}
	hash := passwordHash(ctx, w, v.Password, salt)
	if hash == nil {
		return
	}
	reject := func() { g.recordFailure(ctx, id, want); fail(w, 401, "Check password and code") }
	if subtle.ConstantTimeCompare(hash, want) != 1 {
		reject()
		return
	}
	key := active
	if enable {
		key = pending
	}
	step, backup := g.proof(id, key, strings.TrimSpace(v.Code))
	var codes []string
	var hashes [][]byte
	if enable {
		if step < 0 {
			reject()
			return
		}
		for range 8 {
			code := rand.Text()
			codes = append(codes, code)
			hashes = append(hashes, digest(code))
		}
	}
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		var changed int
		// Lock the account before revoking other sessions, as in password changes.
		err := tx.QueryRow(ctx, `UPDATE accounts SET failures=0,blocked_until=NULL
 WHERE id=$1 AND enabled AND password_hash=$2 AND (blocked_until IS NULL OR blocked_until<=now())
 AND totp_secret IS NOT DISTINCT FROM $3
 AND EXISTS(SELECT 1 FROM sessions WHERE account=$1 AND digest=$4 AND expires>now())
 AND (totp_secret IS NULL OR totp_step<$5 OR $6::bytea=ANY(recovery)) RETURNING id`, id, want, active, session, step, backup).Scan(&changed)
		if err != nil {
			return err
		}
		if enable {
			err = tx.QueryRow(ctx, `UPDATE sessions SET pending_secret=NULL,pending_until=NULL
 WHERE digest=$1 AND pending_secret=$2 AND pending_until>now() RETURNING account`, session, pending).Scan(&changed)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE accounts SET totp_secret=$2,totp_step=$3,recovery=$4 WHERE id=$1", id, pending, step, hashes)
		} else {
			_, err = tx.Exec(ctx, "UPDATE accounts SET totp_secret=NULL,totp_step=-1,recovery='{}' WHERE id=$1", id)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE account=$1 AND digest<>$2", id, session)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		reject()
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 200, map[string]any{"codes": codes})
}
