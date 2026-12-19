package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitialize(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo app")
	if e := os.MkdirAll(filepath.Join(dir, "cmd", "api"), 0755); e != nil {
		t.Fatal(e)
	}
	t.Chdir(dir)
	write := func(p, s string) {
		t.Helper()
		if e := os.WriteFile(p, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	read := func(p string) string {
		t.Helper()
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	write("go.mod", "module "+templatePath+"\n")
	write("cmd/api/main.go", "package main\n// @title "+templateTitle+" API\nimport _ \""+templatePath+"/internal/app\"\n")
	write(".env.example", "APP_PORT=8080\nAUTH_JWT_SECRET=must-not-copy\nDATABASE_URL=private\n")
	for _, sub := range []string{"internal", "docs", "tools"} {
		if e := os.Mkdir(sub, 0755); e != nil {
			t.Fatal(e)
		}
	}
	const path = "example.com/org/store"
	if initialize("store", "bad path", false) == nil {
		t.Fatal("accepted invalid module")
	}
	if e := initialize("store", path, true); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(".env"); !os.IsNotExist(e) || !strings.Contains(read("go.mod"), templatePath) {
		t.Fatal("dry run wrote files")
	}
	if e := initialize("store", path, false); e != nil {
		t.Fatal(e)
	}
	if read(".env") != "APP_PORT=8080\nAUTH_JWT_SECRET=\nDATABASE_URL=\n" || !strings.Contains(read("cmd/api/main.go"), path+"/internal/app") {
		t.Fatal("incorrect init")
	}
	write(".env", "LOCAL=keep")
	if e := initialize("store", path, false); e != nil || read(".env") != "LOCAL=keep" {
		t.Fatal("reinitialization", e)
	}
	if initialize("other", "example.com/other", false) == nil {
		t.Fatal("renamed initialized checkout")
	}
}
