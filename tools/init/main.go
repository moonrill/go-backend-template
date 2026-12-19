// Command init customizes a fresh checkout. It never reads the caller's .env.
package main

import (
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/moonrill/go-backend-template/tools/internal/scaffold"
	"golang.org/x/mod/module"
)

const templateName = "go-backend-" + "template"
const templatePath = "github.com/moonrill/" + templateName
const templateTitle = "Go Backend " + "Template"

func main() {
	name := flag.String("name", "", "application slug, e.g. shop-api")
	path := flag.String("module", "", "Go module path, e.g. example.com/team/shop")
	dry := flag.Bool("dry-run", false, "preview files without writing")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := initialize(*name, *path, *dry); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func initialize(name, path string, dry bool) error {
	if !regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`).MatchString(name) || len(name) > 63 {
		return errors.New("use a lowercase --name with letters, digits and single hyphens")
	}
	if err := module.CheckPath(path); err != nil {
		return err
	}
	current, err := scaffold.Module()
	if err != nil {
		return err
	}
	entry, err := os.ReadFile("cmd/api/main.go")
	if err != nil {
		return err
	}
	var plan scaffold.Plan
	switch {
	case current == path && strings.Contains(string(entry), "// @title "+name+" API"):
	// Repeating init is safe, including after local edits.
	case current != templatePath || !strings.Contains(string(entry), "// @title "+templateTitle+" API"):
		return errors.New("project has already been initialized with different settings")
	default:
		replace := strings.NewReplacer(templatePath, path, templateName, name, templateTitle, name)
		for _, root := range []string{"go.mod", "README.md", "ROADMAP.md", ".env.full.example", "cmd", "internal", "docs", "tools", "tests"} {
			err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
				if errors.Is(err, fs.ErrNotExist) && file == root && root != "go.mod" {
					return nil
				}
				if err != nil {
					return err
				}
				if d.IsDir() {
					if strings.HasPrefix(d.Name(), ".") {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() {
					return nil
				}
				switch filepath.Ext(file) {
				case ".go", ".md", ".yaml", ".mod", ".example":
				default:
					return nil
				}
				data, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				updated := replace.Replace(string(data))
				if updated == string(data) {
					return nil
				}
				content := []byte(updated)
				if filepath.Ext(file) == ".go" {
					content, err = format.Source(content)
					if err != nil {
						return fmt.Errorf("%s: %w", file, err)
					}
				}
				return plan.Add(file, content, false)
			})
			if err != nil {
				return err
			}
		}
	}
	if _, err = os.Lstat(".env"); errors.Is(err, fs.ErrNotExist) {
		sample, err := os.ReadFile(".env.example")
		if err != nil {
			return err
		}
		// Copy only known non-secret defaults. Local edits to example credentials
		// or connection strings must never turn into live credentials.
		lines := strings.Split(string(sample), "\n")
		for i, line := range lines {
			k, v, ok := strings.Cut(line, "=")
			if !ok || strings.HasPrefix(strings.TrimSpace(k), "#") {
				continue
			}
			switch strings.TrimSpace(k) {
			case "APP_PORT", "APP_ENV", "LOG_LEVEL", "DATABASE_ENABLED", "AUTH_ENABLED", "AUTH_COOKIES", "CORS_ORIGINS", "REDIS_ENABLED", "MINIO_ENABLED", "MINIO_ENDPOINT", "MINIO_BUCKET", "MINIO_USE_SSL", "METRICS_ENABLED", "TRACING_ENABLED":
			case "REDIS_URL":
				if strings.TrimSpace(v) != "redis://127.0.0.1:6379/0" {
					lines[i] = k + "="
				}
			default:
				lines[i] = k + "="
			}
		}
		if err = plan.Add(".env", []byte(strings.Join(lines, "\n")), true); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return plan.Apply(dry)
}
