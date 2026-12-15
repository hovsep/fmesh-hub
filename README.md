# fmesh-hub

[![coverage](https://raw.githubusercontent.com/hovsep/fmesh-hub/ci-coverage/coverage.svg)](https://github.com/hovsep/fmesh-hub/tree/ci-coverage)

Extensions for [F-Mesh](https://github.com/hovsep/fmesh): plugins, tools, wrappers, reusable
components and ready-to-use meshes.

## What belongs here

**Hub code is importable, tested and versioned.** If you would `go get` it, it goes here. If you
would read it to learn F-Mesh, it goes in [fmesh-examples](https://github.com/hovsep/fmesh-examples).

Every extension in the hub:

- is its own Go module, with its own `go.mod`, in its own directory;
- has tests that run in CI;
- is released on its own, with a tag named after its directory;
- builds from its own `go.mod` alone, never from a sibling's unreleased code.

## Layout

| Directory | What | Example |
|---|---|---|
| `export/` | Mesh exporters: DOT, Mermaid, D2, PlantUML, JSON, YAML, 3D HTML | [`export`](export) |
| `plugins/<name>/` | Mesh, component and port plugins | [`plugins/profiler`](plugins/profiler), [`plugins/autowire`](plugins/autowire), [`plugins/cron`](plugins/cron), [`plugins/typecheck`](plugins/typecheck), [`plugins/feed`](plugins/feed), [`plugins/statestore`](plugins/statestore), [`plugins/statestore-files`](plugins/statestore-files) |
| `components/<name>/` | Reusable components | none yet |
| `meshes/<name>/` | Ready-to-use meshes | none yet |
| `tools/<name>/` | Programs and wrappers around a mesh | [`tools/debugger`](tools/debugger), [`tools/expr2mesh`](tools/expr2mesh) |

A directory appears with its first extension.

## Using an extension

```bash
go get github.com/hovsep/fmesh-hub/<category>/<name>   # e.g. plugins/cron
go get github.com/hovsep/fmesh-hub/export               # the exporters sit at the top level
```

Each module's README shows how to use it.

Each module pins the fmesh version it supports in its own `go.mod`, so installing one extension
never pulls in another one's dependencies.

## Developing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
