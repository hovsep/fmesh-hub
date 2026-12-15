package statestore_test

import (
	"testing"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh/component"
)

// mustNew builds a component for a test and panics if it cannot. The
// configurations in these tests are fixed, so a failure is a broken test.
func mustNew(name string, opts ...component.Option) *component.Component {
	c, err := component.New(name, opts...)
	if err != nil {
		panic(err)
	}
	return c
}

func mustMesh(t *testing.T, name string, opts ...fmesh.Option) *fmesh.FMesh {
	t.Helper()
	fm, err := fmesh.New(name, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return fm
}
