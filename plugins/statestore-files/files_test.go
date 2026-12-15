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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hovsep/fmesh-hub/plugins/statestore"
	files "github.com/hovsep/fmesh-hub/plugins/statestore-files"
	"github.com/hovsep/fmesh-hub/plugins/statestore/statestoretest"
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

// runCounter builds a fresh mesh with a counter whose store comes from
// storeOpts, as a restarted process would, and runs one activation of it.
func runCounter(t *testing.T, storeOpts ...component.Option) *component.Component {
	t.Helper()
	fm, err := fmesh.New("mesh")
	require.NoError(t, err)
	opts := append([]component.Option{
		component.WithInputs("in"),
		component.WithInitialState(func(s component.State) { s.Set("count", 0) }),
		component.WithActivationFunc(increment),
	}, storeOpts...)
	c, err := component.New("counter", opts...)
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
		c := runCounter(t, files.WithStore(dir))
		assert.Equal(t, want, c.State().Get("count"))
		assert.True(t, c.HasPlugin(statestore.PluginName))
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
	runCounter(t, statestore.WithStore(store, statestore.WithCodec(statestore.JSON())))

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

func TestWithStorePassesStateOptions(t *testing.T) {
	dir := t.TempDir()
	runCounter(t, files.WithStore(dir,
		statestore.WithCodec(statestore.JSON()),
		statestore.WithScopePrefix("app:"),
	))

	store, err := files.New(dir)
	require.NoError(t, err)
	stored, err := store.Load(context.Background(), "app:mesh/counter")
	require.NoError(t, err)
	assert.Equal(t, "1", string(stored["count"]), "the JSON codec was used")
}

func TestWithStoreFailsOnABadDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	_, err := component.New("counter", files.WithStore(filepath.Join(file, "state")))
	require.ErrorContains(t, err, "create state dir")
}

func TestWithStoreOncePerComponent(t *testing.T) {
	_, err := component.New("counter", files.WithStore(t.TempDir()), files.WithStore(t.TempDir()))
	require.ErrorContains(t, err, "already registered")
}

func TestWithStoreAndAnotherStoreFail(t *testing.T) {
	_, err := component.New("counter", statestore.WithStore(statestore.NewMemory()), files.WithStore(t.TempDir()))
	require.ErrorContains(t, err, "already registered", "a component holds one store")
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
		fm, err := fmesh.New("app")
		if err != nil {
			fmt.Println(err)
			return
		}
		c, err := component.New("counter",
			component.WithInputs("in"),
			files.WithStore(dir),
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

// A scope file that cannot be read is an error for Load, and Save does not
// write over what it could not read.
func TestUnreadableScopeFile(t *testing.T) {
	dir := t.TempDir()
	store, err := files.New(dir)
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "s.json"), 0o750)) // a directory where the file goes
	ctx := context.Background()

	_, err = store.Load(ctx, "s")
	require.Error(t, err)

	err = store.Save(ctx, "s", map[string][]byte{"k": []byte("v")}, nil)
	require.Error(t, err)
	info, statErr := os.Stat(filepath.Join(dir, "s.json"))
	require.NoError(t, statErr)
	assert.True(t, info.IsDir(), "Save left the unreadable entry alone")
}
