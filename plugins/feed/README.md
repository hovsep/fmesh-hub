# feed: deliver signals into a running mesh

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/feed/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

A long-running mesh often needs input from outside while it runs: requests, sensor readings,
user actions. `feed` takes them from a channel and puts them on input ports between cycles:

```go
import "github.com/hovsep/fmesh-hub/plugins/feed"

ch := make(chan feed.Message, 8)
fm, err := fmesh.New("server", feed.WithChannel(ch))
...
ch <- feed.PutPayloads("parser", "in", "GET /")
_, err = fm.Run(ctx) // delivered before cycle 1; send more while it runs
```

A mesh that runs while you send needs something that keeps it busy: see the
[long-running recipe](https://github.com/hovsep/fmesh/wiki/602.-Patterns-and-recipes#feeding-a-long-running-mesh).

`feed.WithChannel` is a mesh option that adds the `feed` plugin. A mesh holds one feed. The
sender owns the channel: it picks the buffer and closes it when done.

## Messages

A `feed.Message` is a list of `feed.Delivery` values, each one "put these signals on this input
port". All deliveries of a message land at the same cycle boundary, in order, so several ports
can be fed atomically:

```go
ch <- feed.Message{
    {Component: "auth", Port: "token", Signals: signal.NewGroup(token)},
    {Component: "auth", Port: "request", Signals: signal.NewGroup(req)},
}
```

`feed.PutSignals(component, port, signals...)` and `feed.PutPayloads(component, port, payloads...)`
build a message with one delivery.

## Options

| Option | Default | Effect |
|---|---|---|
| `feed.WithEvery(n)` | 1 | read on cycles `1, 1+n, 1+2n, ...` only |
| `feed.WithBatch(n)` | 1 | messages per read; `0` takes every message already waiting |
| `feed.WithReadTimeout(d)` | 0 | an empty channel is waited on up to `d`; `0` never waits |

## Semantics

- **Between cycles, inputs only.** A read runs in a `BeforeCycle` hook, after the previous
  cycle's drain and before activation, so the signals activate their components in that cycle.
  A message sent during a cycle lands at the next read.
- **The mesh never waits for the channel, and the mesh decides when it stops.** A read takes
  what is there and the cycle runs. A mesh in which nothing activated stops naturally even while
  the channel is open; messages sent after that stay on the channel, and the next `Run` of the
  same mesh reads them. A mesh outlives quiet spells only while something in it stays busy.
  `WithReadTimeout` only lets each read that finds nothing wait up to `d`; if nothing comes, the
  cycle runs as usual, and an idle mesh still stops. It delays every empty read, so it slows a
  busy mesh too. Only the first message of a read waits; the rest of a batch is taken only if
  already there.
- **Waiting components are not kept alive.** A component that waits keeping its inputs
  (`component.ErrWaitKeepingInputs`) for a message from the feed stalls the mesh, and livelock
  detection stops it with `fmesh.ErrLivelockDetected` after `WithLivelockThreshold` cycles
  (default 2) without a message. Raise the threshold, turn detection off, or keep something busy.
- **Atomic checks.** Every target of a message is checked before any signal is put: an unknown
  component or input port, or nil signals, deliver nothing and stop the run with
  `feed.ErrDeliveryFailed`. A port hook (`OnSignalsAdded`) that fails a put undoes that put
  only; deliveries before it stay. An empty message or group delivers nothing.
- **Context.** Port hooks get the run context. A canceled run ends a read timeout at once, and
  the run reports `fmesh.ErrRunCanceled` or `fmesh.ErrTimeLimitExceeded` as usual.
- **Closed channel.** It is not read again for the rest of the run.
- **Determinism.** Which messages land at which boundary depends on when they were sent, so a
  fed run is as deterministic as its sender.
- **Sending from inside the mesh** (an activation function or hook) blocks the run once the
  buffer is full, because only the run reads the channel. Use a `select` with a `default`.
- Invalid options (`nil` channel, `WithEvery` below 1, negative batch or timeout) fail
  `fmesh.New` with `feed.ErrInvalidOption`.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/feed
```

## More

- [Scheduling rules wiki page](https://github.com/hovsep/fmesh/wiki/401.-Scheduling-rules): cycles,
  the drain and the natural stop.
- [API reference](https://pkg.go.dev/github.com/hovsep/fmesh-hub/plugins/feed).
