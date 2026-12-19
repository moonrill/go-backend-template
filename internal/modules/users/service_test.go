package users

import (
	"context"
	"errors"
	"testing"
)

// Only the methods exercised by the service under test should be called.
type memoryUser struct {
	Repository
	saved User
}

func (r *memoryUser) Create(_ context.Context, user User, _ string) (User, error) {
	r.saved = user
	return user, nil
}

func (r *memoryUser) Update(_ context.Context, id string, changes UpdateInput) (User, error) {
	if changes.IsActive != nil {
		r.saved.IsActive = *changes.IsActive
	}
	if changes.FullName != nil {
		r.saved.FullName = *changes.FullName
	}
	return r.saved, nil
}

func (r *memoryUser) List(context.Context, ListUsersFilter) ([]User, int64, error) {
	return []User{r.saved}, 21, nil
}

func TestServiceWithoutAdapters(t *testing.T) {
	ctx := t.Context()
	svc := NewService(&memoryUser{})
	_, err := svc.Create(ctx, CreateInput{Email: "bad"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid input: %v", err)
	}
	user, err := svc.Create(ctx, CreateInput{Email: " Jane@Example.com ", FullName: " Jane "})
	if err != nil || user.Email != "jane@example.com" || user.FullName != "Jane" || user.Role != "user" || !user.IsActive {
		t.Fatalf("create: %+v %v", user, err)
	}
	const id = "11111111-2222-3333-4444-555555555555"
	active := false
	user, err = svc.Update(ctx, id, UpdateInput{IsActive: &active})
	if err != nil || user.IsActive {
		t.Fatalf("disable: %+v %v", user, err)
	}
	name := " June "
	user, err = svc.Update(ctx, id, UpdateInput{FullName: &name})
	if err != nil || user.IsActive || user.FullName != "June" {
		t.Fatalf("partial update: %+v %v", user, err)
	}
	filter, err := ParseListUsersFilter("2", "", "", "", "", "", "")
	if err != nil || filter.SortBy != "created_at" || filter.SortOrder != "desc" {
		t.Fatalf("filter: %+v %v", filter, err)
	}
	rows, meta, err := svc.List(ctx, filter)
	if err != nil || len(rows) != 1 || meta != (PageMeta{Page: 2, PageSize: 20, TotalItems: 21, TotalPages: 2}) {
		t.Fatalf("list: %+v %v", meta, err)
	}
}
