// Package scaffold validates the complete change set before writing any files.
package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

func Module() (string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return "", fmt.Errorf("run from the project root: %w", err)
	}
	name := modfile.ModulePath(data)
	return name, module.CheckPath(name)
}

type Plan struct{ changes []change }
type change struct {
	path          string
	before, after []byte
	mode          fs.FileMode
	create        bool
}

func (p *Plan) Add(path string, content []byte, create bool) error {
	if !filepath.IsLocal(path) {
		return fmt.Errorf("invalid relative path %q", path)
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unsafe output directory %s", dir)
		}
	}
	c := change{path: path, after: content, mode: 0644, create: create}
	info, err := os.Lstat(path)
	if create {
		if err == nil {
			return fmt.Errorf("%s already exists", path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if path == ".env" {
			c.mode = 0600
		}
	} else {
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected regular file %s", path)
		}
		c.mode = info.Mode().Perm()
		c.before, err = os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Equal(c.before, content) {
			return nil
		}
	}
	p.changes = append(p.changes, c)
	return nil
}

func (p Plan) Apply(dry bool) error {
	if len(p.changes) == 0 {
		fmt.Println("No changes.")
		return nil
	}
	for _, c := range p.changes {
		op := "update"
		if c.create {
			op = "create"
		}
		fmt.Println(op, filepath.ToSlash(c.path))
	}
	if dry {
		return nil
	}
	for i, c := range p.changes {
		if err := c.write(); err != nil {
			// Restore only files written during this run.
			for _, prev := range slices.Backward(p.changes[:i]) {
				if prev.create {
					err = errors.Join(err, os.Remove(prev.path))
				} else {
					err = errors.Join(err, os.WriteFile(prev.path, prev.before, prev.mode))
				}
			}
			return err
		}
	}
	return nil
}

func (c change) write() error {
	if c.create {
		if err := os.MkdirAll(filepath.Dir(c.path), 0755); err != nil {
			return err
		}
		f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, c.mode)
		if err != nil {
			return err
		}
		_, err = f.Write(c.after)
		if err = errors.Join(err, f.Close()); err != nil {
			os.Remove(c.path)
		}
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.path), ".scaffold-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(c.after)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), c.mode); err != nil {
		return err
	}
	return os.Rename(f.Name(), c.path)
}
