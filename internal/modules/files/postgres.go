package files

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	reserve(context.Context, string, File) error
	publish(context.Context, string) error
	owned(context.Context, string, string, bool) (bool, error)
	forget(context.Context, string) error
	pending(context.Context) ([]string, error)
}

type Postgres struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Postgres { return &Postgres{db} }

func (p *Postgres) reserve(ctx context.Context, owner string, f File) error {
	_, err := p.db.Exec(ctx, "INSERT INTO files(id,owner_id,media_type,size_bytes) VALUES($1,$2,$3,$4)", f.ID, owner, f.Type, f.Size)
	return err
}

func (p *Postgres) publish(ctx context.Context, id string) error {
	tag, err := p.db.Exec(ctx, "UPDATE files SET ready=true WHERE id=$1", id)
	if err == nil && tag.RowsAffected() != 1 {
		return missing
	}
	return err
}

func (p *Postgres) owned(ctx context.Context, owner, id string, deleting bool) (bool, error) {
	if deleting {
		tag, err := p.db.Exec(ctx, "UPDATE files SET ready=false WHERE id=$1 AND owner_id=$2 AND ready", id, owner)
		return tag.RowsAffected() == 1, err
	}
	var exists bool
	err := p.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM files WHERE id=$1 AND owner_id=$2 AND ready)", id, owner).Scan(&exists)
	return exists, err
}

func (p *Postgres) forget(ctx context.Context, id string) error {
	_, err := p.db.Exec(ctx, "DELETE FROM files WHERE id=$1 AND NOT ready", id)
	return err
}

func (p *Postgres) pending(ctx context.Context) ([]string, error) {
	rows, err := p.db.Query(ctx, "SELECT id FROM files WHERE NOT ready AND created_at<now()-interval '1 hour' ORDER BY created_at LIMIT 100")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
