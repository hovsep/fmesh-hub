# autowire: pipes by naming convention

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/plugins/autowire/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

Big meshes have a lot of obvious wiring: everything that keeps time gets the clock, everything that
reads a metric gets that metric. Written by hand, that is a list to maintain. Forget one entry
and nothing fails: the component just waits for inputs that never come.

`autowire` derives that list from a rule. The rule maps an output port to the name of the input
port that should receive it. Each rule is a mesh option that adds a plugin, and the plugin wires
every match as components are added:

```go
import "github.com/hovsep/fmesh-hub/plugins/autowire"

fm, err := fmesh.New("mesh", autowire.WithBroadcast("time"))

// No PipeTo calls: every output named "time" is piped
// to every input named "time".
err = fm.AddComponents(clock, logger, alerter)
```

## Conventions

| Option | Rule |
|--------|------|
| `autowire.WithBroadcast("time")` | every output named `time` → every input named `time` |
| `autowire.WithBroadcastAs("tick", "time")` | every output named `tick` → every input named `time` |
| `autowire.WithPrefixed("metric_")` | an output → the input named `<prefix><component>_<port>`, e.g. `metric_cpu_load` |
| `autowire.WithRule("name", func(source *component.Component, output *port.Port) string {...})` | your own rule; return `""` to skip |

Wiring runs **in both directions** each time a component is added. The new component's inputs
are matched against outputs already in the mesh, and its outputs against inputs already there. So
the order of `AddComponents` does not matter.

## Several conventions at once

One plugin holds one rule. For more rules, pass more options:

```go
fm, err := fmesh.New("telemetry",
    autowire.WithBroadcastAs("tick", "time"),
    autowire.WithPrefixed("metric_"),
)
```

Each registers under its own name, starting with `autowire.PluginPrefix` (`autowire:broadcast:tick->time`,
`autowire:prefixed:metric_`), so they coexist and `fm.HasPlugin` finds them. The same rule twice is a
duplicate plugin and fails `fmesh.New`. When two different rules match the same output/input pair,
the pipe is created once, not twice.

## Limits

- A component is never wired to **itself**. For a loopback, use `c.LoopbackPipe(out, in)`.
- Ports must exist **before** `AddComponents`. The plugin looks at a component only when it is
  added, so ports added later with `AddInputs`/`AddOutputs` are never wired, and nothing reports it.

## Install

```bash
go get github.com/hovsep/fmesh-hub/plugins/autowire
```

Up to fmesh v1.18.0 this plugin shipped inside fmesh as `github.com/hovsep/fmesh/plugin/autowire`.
Since then the import path changed and the conventions became mesh options:
`fmesh.WithPlugins(autowire.Broadcast("time"))` is now `autowire.WithBroadcast("time")`, and a
custom `&autowire.Plugin{InputNameFor: f}` is now `autowire.WithRule("name", f)`.

## More

- [Plugins wiki page](https://github.com/hovsep/fmesh/wiki/502.-Plugins): how mesh plugins work
  and when to write your own.
- [API reference](https://pkg.go.dev/github.com/hovsep/fmesh-hub/plugins/autowire).
