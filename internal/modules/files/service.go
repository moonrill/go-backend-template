// Package files stores private images under server-generated keys.
package files

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/moonrill/go-backend-template/internal/platform/storage/minio"
)

const maxBytes = 5 << 20

var invalid = errors.New("invalid image")
var missing = errors.New("file not found")

type File struct {
	ID   string `json:"id"`
	Type string `json:"media_type"`
	Size int64  `json:"size_bytes"`
}

type Service struct {
	repo    Repository
	storage minio.Storage
}

func NewService(r Repository, s minio.Storage) *Service { return &Service{r, s} }

func (s *Service) upload(ctx context.Context, owner string, src io.Reader) (File, error) {
	data, err := io.ReadAll(io.LimitReader(src, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return File{}, invalid
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8000000/cfg.Height {
		return File{}, invalid
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return File{}, invalid
	}
	f := File{ID: uuid.NewString(), Type: "image/" + kind, Size: int64(len(data))}
	if err = s.repo.reserve(ctx, owner, f); err != nil {
		return File{}, err
	}
	if err = s.storage.PutObject(ctx, "files/"+f.ID, bytes.NewReader(data), f.Size, f.Type); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.remove(cleanup, f.ID)
		return File{}, err
	}
	// On ambiguous commit leave the object tracked for the pending-row sweeper.
	return f, s.repo.publish(ctx, f.ID)
}

func (s *Service) remove(ctx context.Context, id string) error {
	if err := s.storage.DeleteObject(ctx, "files/"+id); err != nil {
		return err
	}
	return s.repo.forget(ctx, id)
}

func (s *Service) Cleanup(ctx context.Context) error {
	ids, err := s.repo.pending(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, id := range ids {
		if err = s.remove(ctx, id); err != nil {
			failed = err
		}
	}
	return failed
}
