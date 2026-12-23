package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

type edit struct {
	path          string
	before, after []byte
	mode          os.FileMode
}

// Supported client paths are one or two components deep. Don't follow a
// checkout's symlink to a global config, even when previewing a change.
func read(path string) (edit, error) {
	e := edit{path: path, mode: 0600}
	dir, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	if !dir.IsDir() {
		return e, fmt.Errorf("%s: expected a directory, not a file or symlink", filepath.Dir(path))
	}
	file, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	if !file.Mode().IsRegular() {
		return e, fmt.Errorf("%s: expected a regular file, not a symlink", path)
	}
	e.mode = file.Mode().Perm()
	e.before, err = os.ReadFile(path)
	return e, err
}

func (e edit) check() error {
	current, err := read(e.path)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current.before, e.before) || current.mode != e.mode {
		return fmt.Errorf("%s changed; retry", e.path)
	}
	return nil
}

func (e edit) apply() error {
	if e.after == nil {
		return nil
	}
	if err := e.check(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(e.path), 0700); err != nil {
		return err
	}
	return replace(e.path, e.after, e.mode)
}

func replace(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ghostplex-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type object = map[string]any

// Standard JSON decoding silently drops earlier duplicate keys. Refuse to
// rewrite an ambiguous document, including in unrelated client settings.
func uniqueKeys(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		if tok == json.Delim('{') {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			if seen[name] {
				return fmt.Errorf("duplicate JSON key %q", name)
			}
			seen[name] = true
		}
		if err := uniqueKeys(d); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func (e edit) config() (object, error) {
	root := object{}
	if e.before == nil {
		return root, nil
	}
	var err error
	if filepath.Ext(e.path) == ".toml" {
		err = toml.Unmarshal(e.before, &root)
	} else {
		if !utf8.Valid(e.before) || !json.Valid(e.before) {
			return nil, fmt.Errorf("%s: expected strict JSON", e.path)
		}
		d := json.NewDecoder(bytes.NewReader(e.before))
		d.UseNumber()
		if err := uniqueKeys(d); err != nil {
			return nil, fmt.Errorf("%s: %w", e.path, err)
		}
		d = json.NewDecoder(bytes.NewReader(e.before))
		d.UseNumber()
		err = d.Decode(&root)
		if err == nil && root == nil {
			err = errors.New("expected a JSON object")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.path, err)
	}
	return root, nil
}

type config struct {
	edit
	root, section object
}

func load(path, key string) (config, error) {
	e, err := read(path)
	if err != nil {
		return config{}, err
	}
	root, err := e.config()
	if err != nil {
		return config{}, err
	}
	if _, exists := root[key]; !exists {
		root[key] = object{}
	}
	section, ok := root[key].(object)
	if !ok {
		return config{}, fmt.Errorf("%s: expected an object at %s", path, key)
	}
	return config{e, root, section}, nil
}

func (e *config) encodeJSON() error {
	data, err := json.MarshalIndent(e.root, "", "  ")
	if err != nil {
		return err
	}
	e.after = append(data, '\n')
	return nil
}

// Check the entire preview before the first write. If a later write fails,
// undo only files that still match what we wrote, in reverse order.
func applyWithRollback(edits []edit) error {
	for _, e := range edits {
		if err := e.check(); err != nil {
			return err
		}
	}
	for i, e := range edits {
		if err := e.apply(); err != nil {
			for j := i - 1; j >= 0; j-- {
				undo := edits[j]
				if undo.after == nil {
					continue
				}
				undo.before, undo.after = undo.after, undo.before
				var rollback error
				if undo.after != nil {
					rollback = undo.apply()
				} else if rollback = undo.check(); rollback == nil {
					rollback = os.Remove(undo.path)
				}
				if rollback != nil {
					err = errors.Join(err, fmt.Errorf("manual rollback needed: %w", rollback))
				}
			}
			return err
		}
	}
	return nil
}
