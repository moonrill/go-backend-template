package auth

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/moonrill/go-backend-template/internal/config"
	"github.com/moonrill/go-backend-template/internal/modules/users"
	"github.com/moonrill/go-backend-template/internal/platform/postgres/sqlc"
	"github.com/redis/go-redis/v9"
)

var ErrStore = errors.New("session storage unavailable")

type Device struct {
	IP    string `json:"ip_address" validate:"required"`
	Agent string `json:"user_agent" validate:"required"`
}
type Session struct {
	ID string `json:"id" validate:"required"`
	Device
	Created time.Time `json:"created_at" validate:"required"`
	Updated time.Time `json:"updated_at" validate:"required"`
	Expires time.Time `json:"expires_at" validate:"required"`
	Current bool      `json:"current" validate:"required"`
}
type stored struct {
	Session
	Hash []byte
}

func ConfiguredService(p *Postgres, u *users.Service, key string, m Mailer, o config.AuthOptions) *Service {
	p.opt = o.Defaults()
	s := NewService(p, u, key, m)
	s.opt = p.opt
	return s
}
func (p *Postgres) UseRedis(r *redis.Client) { p.cache = r }

func sessionKey(uid string, version int64) string {
	return fmt.Sprintf("auth:sessions:%s:%d", uid, version)
}
func lookup(hash []byte) string { return "auth:refresh:" + hex.EncodeToString(hash) }

func (p *Postgres) load(ctx context.Context, tx pgx.Tx, uid, key string) ([]stored, error) {
	if p.cache != nil {
		b, e := p.cache.Get(ctx, key).Bytes()
		if errors.Is(e, redis.Nil) {
			return nil, nil
		}
		var rows []stored
		if e != nil || json.Unmarshal(b, &rows) != nil {
			return nil, ErrStore
		}
		return slices.DeleteFunc(rows, func(s stored) bool { return !s.Expires.After(time.Now()) }), nil
	}
	rows, e := tx.Query(ctx, `SELECT id,ip_address,user_agent,created_at,updated_at,expires_at,refresh_hash FROM auth_sessions
 WHERE user_id=$1 AND revoked_at IS NULL AND expires_at>now() ORDER BY created_at,id FOR UPDATE`, uid)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (stored, error) {
		var v stored
		e := r.Scan(&v.ID, &v.IP, &v.Agent, &v.Created, &v.Updated, &v.Expires, &v.Hash)
		return v, e
	})
}

// Session writers serialize on the user row, including across API replicas.
// Redis holds the bounded list and a TTL lookup per refresh digest. A changed
// auth_version makes every prior list inaccessible, even during a Redis outage.
func (p *Postgres) save(ctx context.Context, tx pgx.Tx, uid, key string, before, after []stored) error {
	previous := map[string]stored{}
	for _, r := range before {
		previous[r.ID] = r
	}
	var pipe redis.Pipeliner
	if p.cache != nil {
		pipe = p.cache.TxPipeline()
	}
	var latest time.Time
	for _, r := range after {
		if r.Expires.After(latest) {
			latest = r.Expires
		}
		old, exists := previous[r.ID]
		delete(previous, r.ID)
		if exists && bytes.Equal(old.Hash, r.Hash) {
			continue
		}
		if pipe != nil {
			if time.Until(r.Expires) < time.Millisecond {
				return ErrUnauthorized
			}
			if exists {
				pipe.Del(ctx, lookup(old.Hash))
			}
			pipe.SetArgs(ctx, lookup(r.Hash), uid, redis.SetArgs{TTL: max(time.Millisecond, time.Until(r.Expires))})
			continue
		}
		var err error
		if !exists {
			_, err = tx.Exec(ctx, `INSERT INTO auth_sessions(id,user_id,refresh_hash,expires_at,ip_address,user_agent,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$7)`, r.ID, uid, r.Hash, r.Expires, r.IP, r.Agent, r.Created)
		} else {
			_, err = tx.Exec(ctx, `UPDATE auth_sessions SET refresh_hash=$2, expires_at=$3,updated_at=$4 WHERE id=$1`, r.ID, r.Hash, r.Expires, r.Updated)
		}
		if err != nil {
			return err
		}
	}
	for _, r := range previous {
		if pipe != nil {
			pipe.Del(ctx, lookup(r.Hash))
			continue
		}
		if _, err := tx.Exec(ctx, "UPDATE auth_sessions SET revoked_at=now(),updated_at=now() WHERE id=$1", r.ID); err != nil {
			return err
		}
	}
	if pipe != nil {
		if len(after) == 0 {
			pipe.Del(ctx, key)
		} else {
			b, err := json.Marshal(after)
			if err != nil {
				return err
			}
			pipe.SetArgs(ctx, key, b, redis.SetArgs{TTL: max(time.Millisecond, time.Until(latest))})
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return ErrStore
		}
	}
	return nil
}

func (p *Postgres) mutate(ctx context.Context, uid string, fn func(pgx.Tx, []stored) ([]stored, error)) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		var version int64
		if e := tx.QueryRow(ctx, "SELECT auth_version FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL FOR UPDATE", uid).Scan(&version); e != nil {
			return missing(e)
		}
		key := sessionKey(uid, version)
		rows, e := p.load(ctx, tx, uid, key)
		if e != nil {
			return e
		}
		after, e := fn(tx, slices.Clone(rows))
		if e != nil {
			return e
		}
		return p.save(ctx, tx, uid, key, rows, after)
	})
}
func (p *Postgres) Start(ctx context.Context, a Account, hash []byte, d Device, code string) (id Identity, err error) {
	err = p.mutate(ctx, a.ID, func(tx pgx.Tx, rows []stored) ([]stored, error) {
		var valid bool
		e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_credentials WHERE user_id=$1 AND password_hash=$2 AND $3::text='')
 OR EXISTS(SELECT 1 FROM auth_accounts WHERE user_id=$1 AND provider=$3 AND subject=$4)`, a.ID, a.Hash, a.Provider, a.Subject).Scan(&valid)
		if e != nil {
			return nil, e
		}
		if !valid {
			return nil, ErrUnauthorized
		}
		if e = p.checkFactor(ctx, tx, a.ID, code, false); e != nil {
			return nil, e
		}
		now := time.Now().UTC()
		id = Identity{ID: a.ID, Session: uuid.NewString(), Expires: now.Add(p.opt.Refresh)}
		rows = append(rows, stored{Session{ID: id.Session, Device: d, Created: now, Updated: now, Expires: id.Expires}, hash})
		return rows[max(0, len(rows)-p.opt.Max):], nil
	})
	return
}
func (p *Postgres) Rotate(ctx context.Context, old, next []byte) (id Identity, err error) {
	var uid string
	if p.cache == nil {
		err = p.pool.QueryRow(ctx, "SELECT user_id FROM auth_sessions WHERE refresh_hash=$1", old).Scan(&uid)
		if err != nil {
			return id, missing(err)
		}
	} else {
		uid, err = p.cache.Get(ctx, lookup(old)).Result()
		if errors.Is(err, redis.Nil) {
			return id, ErrUnauthorized
		}
		if err != nil {
			return id, ErrStore
		}
	}
	err = p.mutate(ctx, uid, func(_ pgx.Tx, rows []stored) ([]stored, error) {
		for i, r := range rows {
			if bytes.Equal(r.Hash, old) && r.Expires.After(time.Now()) {
				r.Hash = next
				r.Updated = time.Now().UTC()
				if p.opt.Sliding {
					r.Expires = r.Updated.Add(p.opt.Refresh)
				}
				rows[i] = r
				id = Identity{ID: uid, Session: r.ID, Expires: r.Expires}
				return rows, nil
			}
		}
		return nil, ErrUnauthorized
	})
	return
}
func (p *Postgres) Resolve(ctx context.Context, uid, sid string) (Identity, error) {
	id := Identity{ID: uid, Session: sid}
	if p.cache == nil {
		role, e := p.q.SessionRole(ctx, sqlc.SessionRoleParams{UserID: uid, SessionID: sid})
		id.Role = role
		return id, missing(e)
	}
	var version int64
	if e := p.pool.QueryRow(ctx, "SELECT role,auth_version FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL", uid).Scan(&id.Role, &version); e != nil {
		return id, missing(e)
	}
	rows, e := p.load(ctx, nil, uid, sessionKey(uid, version))
	if e != nil {
		return id, e
	}
	for _, r := range rows {
		if r.ID == sid {
			return id, nil
		}
	}
	return id, ErrUnauthorized
}
func (p *Postgres) Revoke(ctx context.Context, id Identity, all bool) error {
	op := "one"
	if all {
		op = "all"
	}
	_, e := p.Sessions(ctx, id, op, id.Session)
	return e
}
func (p *Postgres) Sessions(ctx context.Context, id Identity, op, target string) ([]Session, error) {
	result := []Session{}
	err := p.mutate(ctx, id.ID, func(_ pgx.Tx, rows []stored) ([]stored, error) {
		if !slices.ContainsFunc(rows, func(r stored) bool { return r.ID == id.Session }) {
			return nil, ErrUnauthorized
		}
		out := rows[:0]
		for _, r := range rows {
			current := r.ID == id.Session
			if op == "all" || op == "others" && !current || op == "one" && r.ID == target {
				continue
			}
			view := r.Session
			view.Current = current
			result = append(result, view)
			out = append(out, r)
		}
		if op == "one" && len(rows) == len(out) {
			return nil, ErrSessionMissing
		}
		return out, nil
	})
	return result, err
}

var ErrSessionMissing = errors.New("session not found")
