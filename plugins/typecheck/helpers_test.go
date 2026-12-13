package typecheck

import "github.com/hovsep/fmesh/component"

// mustComponent builds a component for a test and panics if it cannot. The
// configurations in these tests are fixed, so a failure is a broken test.
func mustComponent(name string, opts ...component.Option) *component.Component {
	c, err := component.New(name, opts...)
	if err != nil {
		panic(err)
	}
	return c
}
