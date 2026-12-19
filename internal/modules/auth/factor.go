package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
)

var ErrFactor = errors.New("authenticator code required")

func (p *Postgres) factorCipher() (cipher.AEAD, error) {
	if !p.opt.TOTP {
		return nil, ErrForbidden
	}
	block, e := aes.NewCipher(p.opt.FactorKey)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Caller holds the user lock. Consume a time step only once, including on
// simultaneous password and provider logins. Never bypass enrolled factors.
func (p *Postgres) checkFactor(ctx context.Context, tx pgx.Tx, uid, code string, enrolling bool) error {
	var encrypted []byte
	var last int64
	e := tx.QueryRow(ctx, `SELECT secret,last_step FROM auth_factors WHERE user_id=$1 AND enabled=$2
 AND (enabled OR created_at>now()-interval '10 minutes') FOR UPDATE`, uid, !enrolling).Scan(&encrypted, &last)
	if errors.Is(e, pgx.ErrNoRows) {
		if enrolling {
			return ErrInvalid
		}
		return nil
	}
	if e != nil {
		return e
	}
	if len(code) != 6 {
		return ErrFactor
	}
	box, e := p.factorCipher()
	if e != nil {
		return e
	}
	secret, e := box.Open(nil, nil, encrypted, []byte(uid))
	if e != nil {
		return ErrForbidden
	}
	now := time.Now().Unix() / 30
	for _, step := range []int64{now, now - 1, now + 1} {
		if step <= last {
			continue
		}
		valid, e := totp.ValidateCustom(code, string(secret), time.Unix(step*30, 0), totp.ValidateOpts{Period: 30, Skew: 0, Digits: 6})
		if e != nil {
			return e
		}
		if valid {
			_, e = tx.Exec(ctx, "UPDATE auth_factors SET enabled=true,last_step=$2 WHERE user_id=$1", uid, step)
			return e
		}
	}
	return ErrFactor
}

func (p *Postgres) Factor(ctx context.Context, id Identity, action, value string) (string, error) {
	var result string
	e := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, e := q.LockActiveUser(ctx, id.ID); e != nil {
			return missing(e)
		}
		switch action {
		case "setup":
			hash, e := q.CurrentHash(ctx, id.ID)
			if e != nil {
				return missing(e)
			}
			if len(value) > 72 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(value)) != nil {
				return ErrUnauthorized
			}
			box, e := p.factorCipher()
			if e != nil {
				return e
			}
			key, e := totp.Generate(totp.GenerateOpts{Issuer: issuer, AccountName: id.ID})
			if e != nil {
				return e
			}
			secret := box.Seal(nil, nil, []byte(key.Secret()), []byte(id.ID))
			tag, e := tx.Exec(ctx, `INSERT INTO auth_factors(user_id,secret) VALUES($1,$2)
 ON CONFLICT(user_id) DO UPDATE SET secret=excluded.secret,created_at=now() WHERE NOT auth_factors.enabled`, id.ID, secret)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return ErrForbidden
			}
			result = key.URL()
			return nil
		case "enable", "disable":
			if e := p.checkFactor(ctx, tx, id.ID, value, action == "enable"); e != nil {
				return e
			}
			if action == "disable" {
				tag, e := tx.Exec(ctx, "DELETE FROM auth_factors WHERE user_id=$1 AND enabled", id.ID)
				if e != nil {
					return e
				}
				if tag.RowsAffected() != 1 {
					return ErrInvalid
				}
			}
			return invalidate(ctx, q, id.ID)
		default:
			return ErrInvalid
		}
	})
	return result, e
}
