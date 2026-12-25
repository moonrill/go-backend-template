// Command generator creates a private, owner-scoped module without editing routes.
package main

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	"github.com/moonrill/go-backend-template/tools/internal/scaffold"
	"golang.org/x/mod/module"
)

//go:embed templates/*.tmpl
var files embed.FS

type options struct {
	Name, Module, Prefix  string
	Query, Migration, Dry bool
}

func main() {
	var o options
	flag.StringVar(&o.Name, "module", "", "package and table, e.g. projects")
	flag.BoolVar(&o.Migration, "migration", false, "create a migration pair")
	flag.BoolVar(&o.Query, "query", false, "create and use a sqlc query")
	flag.BoolVar(&o.Dry, "dry-run", false, "preview only")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := generate(o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(o options) error {
	var err error
	o.Module, err = scaffold.Module()
	if err != nil {
		return err
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`).MatchString(o.Name) ||
		!token.IsIdentifier(o.Name) || module.CheckFilePath(o.Name) != nil ||
		o.Name == "testdata" || o.Name == "main" || o.Name == "schema_migrations" ||
		strings.HasSuffix(o.Name, "_test") || strings.HasPrefix(o.Name, "pg_") || strings.HasPrefix(o.Name, "auth_") {
		return errors.New("invalid --module: use a lowercase Go package name, e.g. projects")
	}
	o.Prefix = strings.ToUpper(o.Name[:1]) + strings.ReplaceAll(o.Name[1:], "_", "")
	dir := filepath.Join("internal", "modules", o.Name)
	if _, err = os.Lstat(dir); err == nil {
		return fmt.Errorf("module %s already exists", o.Name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	t, err := template.ParseFS(files, "templates/*.tmpl")
	if err != nil {
		return err
	}
	var plan scaffold.Plan
	add := func(name, path string) error {
		var buf bytes.Buffer
		if err := t.ExecuteTemplate(&buf, name+".tmpl", o); err != nil {
			return err
		}
		data := buf.Bytes()
		if strings.HasSuffix(path, ".go") {
			formatted, err := format.Source(data)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			data = formatted
		}
		return plan.Add(path, data, true)
	}
	for _, name := range []string{"entity", "dto", "errors", "handler", "service", "repository", "postgres", "handler_test", "service_test", "integration_test"} {
		if name == "integration_test" && !o.Migration {
			continue
		}
		if err := add(name, filepath.Join(dir, name+".go")); err != nil {
			return err
		}
	}
	if o.Query {
		if err := add("query", filepath.Join("internal", "platform", "postgres", "queries", o.Name+".sql")); err != nil {
			return err
		}
	}
	if o.Migration {
		prefix, err := nextMigration(o.Name)
		if err != nil {
			return err
		}
		for _, direction := range []string{"up", "down"} {
			if err := add(direction, prefix+"."+direction+".sql"); err != nil {
				return err
			}
		}
	}
	if err = plan.Apply(o.Dry); err != nil {
		return err
	}
	if o.Query {
		fmt.Println("Run make sqlc before building.")
	}
	fmt.Printf("Register GET /api/%s behind a.Require in internal/server/wiring.go. Choose access rules before exposing it. See docs/development.md#creating-a-module.\n", o.Name)
	return nil
}

func nextMigration(name string) (string, error) {
	entries, err := os.ReadDir("migrations")
	if err != nil {
		return "", err
	}
	pattern := regexp.MustCompile(`^([0-9]+)_(.+)\.(up|down)\.sql$`)
	pairs := map[int]string{}
	seen := map[string]bool{}
	highest := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := pattern.FindStringSubmatch(entry.Name())
		if parts == nil {
			return "", fmt.Errorf("invalid migration %s", entry.Name())
		}
		n, e := strconv.Atoi(parts[1])
		key := strconv.Itoa(n) + parts[3]
		if e != nil || n < 1 || n >= 999999 || seen[key] || pairs[n] != "" && pairs[n] != parts[2] || strings.EqualFold(parts[2], "create_"+name) {
			return "", fmt.Errorf("conflicting migration %s", entry.Name())
		}
		seen[key] = true
		pairs[n] = parts[2]
		highest = max(highest, n)
	}
	if len(seen) != 2*len(pairs) {
		return "", errors.New("incomplete migration pair")
	}
	return filepath.Join("migrations", fmt.Sprintf("%06d_create_%s", highest+1, name)), nil
}
