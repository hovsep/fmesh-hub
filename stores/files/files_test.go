package files_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/statestore"
	"github.com/hovsep/fmesh/statestore/statestoretest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hovsep/fmesh-hub/stores/files"
)

func TestConformance(t *testing.T) {
	statestoretest.Run(t, func(t *testing.T) statestore.Store {
		s, err := files.New(t.TempDir())
		require.NoError(t, err)
		return s
	})
}

func increment(_ context.Context, this *component.Component) error {
	n, err := this.State().GetTyped[int]("count")
	if err != nil {
		return err
	}
	this.State().Set("count", n+1)
	return nil
}

// runCounter builds a fresh mesh on store, as a restarted process would, and
// runs one activation of its counter.
func runCounter(t *testing.T, store statestore.Store, opts ...component.StateOption) *component.Component {
	t.Helper()
	fm, err := fmesh.New("mesh")
	require.NoError(t, err)
	c, err := component.New("counter",
		component.WithInputs("in"),
		component.WithStateStore(store, opts...),
		component.WithInitialState(func(s component.State) { s.Set("count", 0) }),
		component.WithActivationFunc(increment),
	)
	require.NoError(t, err)
	require.NoError(t, fm.AddComponents(c))
	require.NoError(t, c.InputByName("in").PutPayloads("tick"))
	_, err = fm.Run(context.Background())
	require.NoError(t, err)
	return c
}

func TestStateSurvivesRestarts(t *testing.T) {
	dir := t.TempDir()
	for want := 1; want <= 3; want++ {
		store, err := files.New(dir)
		require.NoError(t, err)
		assert.Equal(t, want, runCounter(t, store).State().Get("count"))
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "one file per scope, no temp files left")
	assert.Equal(t, "mesh%2Fcounter.json", entries[0].Name())
}

func TestJSONCodecIsReadable(t *testing.T) {
	dir := t.TempDir()
	store, err := files.New(dir)
	require.NoError(t, err)
	runCounter(t, store, component.WithStateCodec(statestore.JSON()))

	// The JSON codec turns ints into float64, so a second run would fail
	// GetTyped[int]: read the file instead.
	stored, err := store.Load(context.Background(), "mesh/counter")
	require.NoError(t, err)
	assert.Equal(t, "1", string(stored["count"]), "the value is plain JSON")
}

func TestBrokenFile(t *testing.T) {
	dir := t.TempDir()
	store, err := files.New(dir)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mesh%2Fcounter.json"), []byte("{broken"), 0o600))
	_, err = store.Load(context.Background(), "mesh/counter")
	require.ErrorContains(t, err, "parse")
}

func TestEmptiedScopeRemovesItsFile(t *testing.T) {
	dir := t.TempDir()
	store, err := files.New(dir)
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, store.Save(ctx, "s", map[string][]byte{"k": []byte("v")}, nil))
	require.NoError(t, store.Save(ctx, "s", nil, []string{"k"}))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestStoresOnOneDirectoryShareALock(t *testing.T) {
	dir := t.TempDir()
	a, err := files.New(dir)
	require.NoError(t, err)
	b, err := files.New(filepath.Join(dir, ".")) // same directory, other spelling
	require.NoError(t, err)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 32 {
		s := a
		if i%2 == 1 {
			s = b
		}
		wg.Go(func() {
			key := fmt.Sprintf("k%d", i)
			assert.NoError(t, s.Save(ctx, "shared", map[string][]byte{key: []byte(key)}, nil))
		})
	}
	wg.Wait()
	got, err := a.Load(ctx, "shared")
	require.NoError(t, err)
	assert.Len(t, got, 32, "no update lost between the two stores")
}

func TestNewCreatesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")
	_, err := files.New(dir)
	require.NoError(t, err)
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

// A counter that keeps counting across restarts: every process builds a new
// mesh on the same directory.
func Example() {
	dir, err := os.MkdirTemp("", "state")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	for restart := range 3 {
		store, err := files.New(dir)
		if err != nil {
			fmt.Println(err)
			return
		}
		fm, err := fmesh.New("app")
		if err != nil {
			fmt.Println(err)
			return
		}
		c, err := component.New("counter",
			component.WithInputs("in"),
			component.WithStateStore(store),
			component.WithInitialState(func(s component.State) { s.Set("count", 0) }),
			component.WithActivationFunc(increment),
		)
		if err != nil {
			fmt.Println(err)
			return
		}
		if err := fm.AddComponents(c); err != nil {
			fmt.Println(err)
			return
		}
		if err := c.InputByName("in").PutPayloads("tick"); err != nil {
			fmt.Println(err)
			return
		}
		if _, err := fm.Run(context.Background()); err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println("process", restart, "count", c.State().Get("count"))
	}
	// Output:
	// process 0 count 1
	// process 1 count 2
	// process 2 count 3
}
