package main

import (
	"os"
	"testing"
)

func TestGenerator(t *testing.T) {
	t.Chdir(t.TempDir())
	write := func(p string) {
		t.Helper()
		if e := os.WriteFile(p, []byte("module example.com/test\n"), 0644); e != nil {
			t.Fatal(e)
		}
	}
	write("go.mod")
	for _, name := range []string{"", "../users", "main", "testdata", "CON", "Bad-name", "func", "auth_accounts", "pg_class"} {
		if generate(options{Name: name}) == nil {
			t.Fatal("accepted", name)
		}
	}
	if e := os.Mkdir("migrations", 0755); e != nil {
		t.Fatal(e)
	}
	write("migrations/000001_create_users.up.sql")
	opt := options{Name: "projects", Migration: true, Query: true}
	if generate(opt) == nil {
		t.Fatal("accepted incomplete migration")
	}
	write("migrations/000001_create_users.down.sql")
	write("migrations/000001_other.down.sql")
	if generate(opt) == nil {
		t.Fatal("accepted duplicate migration number")
	}
	if e := os.Remove("migrations/000001_other.down.sql"); e != nil {
		t.Fatal(e)
	}
	opt.Dry = true
	if e := generate(opt); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat("internal"); !os.IsNotExist(e) {
		t.Fatal("unexpected files")
	}
	opt.Dry = false
	if e := generate(opt); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"internal/modules/projects/service.go", "internal/modules/projects/integration_test.go", "internal/platform/postgres/queries/projects.sql", "migrations/000002_create_projects.up.sql", "migrations/000002_create_projects.down.sql"} {
		if _, e := os.Stat(p); e != nil {
			t.Fatal(e)
		}
	}
	if generate(opt) == nil {
		t.Fatal("overwrote an existing module")
	}
	if e := generate(options{Name: "reviews"}); e != nil {
		t.Fatal(e)
	}
}
