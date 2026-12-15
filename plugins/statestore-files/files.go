// Package files keeps component State in files: one JSON file per scope in a
// directory, written atomically.
//
// [WithStore] is a component option: the statestore plugin
// (github.com/hovsep/fmesh-hub/plugins/statestore) over a file store:
//
//	c, err := component.New("counter", files.WithStore("/var/lib/myapp/state"), ...)
//
// [New] returns the statestore.Store behind it, for code that wants the store
// value itself: statestore.WithStore(store), or a test.
package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/hovsep/fmesh-hub/plugins/statestore"
)

// Store is a statestore.Store that keeps one JSON file per scope in a
// directory. A save writes a temporary file and renames it over the old one,
// so a crash leaves either the old or the new file, never half of one. Values
// are the codec's bytes, base64 inside the JSON.
//
// Loads and saves are serialized per directory, across all scopes and all
// Store values on that directory in this process. Two processes writing the
// same scope is last-write-wins, as with any store without locking.
type Store struct {
	dir string
	mu  *sync.Mutex
}

// dirLocks holds one lock per absolute directory, shared by every Store on it.
var dirLocks sync.Map // string -> *sync.Mutex

var _ statestore.Store = (*Store)(nil)

// New returns a store under dir, creating the directory if needed.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve state dir: %w", err)
	}
	mu, _ := dirLocks.LoadOrStore(abs, &sync.Mutex{})
	return &Store{dir: abs, mu: mu.(*sync.Mutex)}, nil
}

// path maps a scope to a file name. Escaping keeps "/", ":" and other
// separators out of the name. On a case-insensitive file system, scopes that
// differ only in case share a file.
func (f *Store) path(scope string) string {
	name := strings.ReplaceAll(url.PathEscape(scope), ":", "%3A")
	return filepath.Join(f.dir, name+".json")
}

// Load implements statestore.Store.
func (f *Store) Load(_ context.Context, scope string) (map[string][]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.read(scope)
}

func (f *Store) read(scope string) (map[string][]byte, error) {
	data, err := os.ReadFile(f.path(scope))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string][]byte{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", f.path(scope), err)
	}
	return out, nil
}

// Save implements statestore.Store.
func (f *Store) Save(_ context.Context, scope string, put map[string][]byte, del []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	stored, err := f.read(scope)
	if err != nil {
		return err
	}
	maps.Copy(stored, put)
	for _, k := range del {
		delete(stored, k)
	}
	if len(stored) == 0 {
		if rmErr := os.Remove(f.path(scope)); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			return rmErr
		}
		return nil
	}

	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, ".statestore-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}
	if err := tmp.Close(); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	if err := os.Rename(tmp.Name(), f.path(scope)); err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	// The new file is in place. An error now would tell the component the
	// save did not happen, so syncing the directory is best effort.
	syncDir(f.dir)
	return nil
}

// syncDir makes a rename in dir durable, where the file system allows it.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // dir is the store's own directory
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
