// Package typecheck adds opt-in payload type checks to F-Mesh ports.
//
// Signals stay untyped: a payload is any, and one pipe can carry anything. A
// check only moves the failure from the reader (signal.As[T] deep inside an
// activation function) to the moment the signal reaches the port, where the
// error names the component, the port and both types.
//
// [WithType] is a port option that adds a port plugin, so it goes wherever a
// port is created: component.WithInput, component.WithIndexedInputs,
// port.NewInput and their output siblings. The plugin registers an
// OnSignalsAdded port hook, which gates the put: a rejected batch is rolled
// back and the put returns an error wrapping [ErrUnexpectedType]. On an input
// port that is the drain delivering through a pipe, and a failed drain stops
// the run under every error strategy, IgnoreAll included. On an output port it
// is the activation function's own PutSignals call, so the mesh's error
// strategy decides what happens next.
package typecheck
