# fmesh-hub test coverage: 90.2%

1745 of 1934 statements over 10 modules, each measured from its own
`go.mod` with `go test -coverpkg=./... ./...` on
[`e0e8d5d5d4f1`](https://github.com/hovsep/fmesh-hub/commit/e0e8d5d5d4f1fb01c371fd0689c4d9a02d5275e9).
Every module has its own badge at `<module>/coverage.svg`.

## Modules

| Module | Coverage | Statements | Report |
|---|---|---|---|
| `export` | 81.0% | 465 / 574 | [source HTML (download)](export/coverage.html) · [profile](export/coverage.out) |
| `plugins/autowire` | 100.0% | 37 / 37 | [source HTML (download)](plugins/autowire/coverage.html) · [profile](plugins/autowire/coverage.out) |
| `plugins/cron` | 100.0% | 85 / 85 | [source HTML (download)](plugins/cron/coverage.html) · [profile](plugins/cron/coverage.out) |
| `plugins/feed` | 100.0% | 68 / 68 | [source HTML (download)](plugins/feed/coverage.html) · [profile](plugins/feed/coverage.out) |
| `plugins/profiler` | 99.6% | 235 / 236 | [source HTML (download)](plugins/profiler/coverage.html) · [profile](plugins/profiler/coverage.out) |
| `plugins/statestore` | 93.0% | 238 / 256 | [source HTML (download)](plugins/statestore/coverage.html) · [profile](plugins/statestore/coverage.out) |
| `plugins/statestore-files` | 84.7% | 50 / 59 | [source HTML (download)](plugins/statestore-files/coverage.html) · [profile](plugins/statestore-files/coverage.out) |
| `plugins/typecheck` | 100.0% | 28 / 28 | [source HTML (download)](plugins/typecheck/coverage.html) · [profile](plugins/typecheck/coverage.out) |
| `tools/debugger` | 92.8% | 220 / 237 | [source HTML (download)](tools/debugger/coverage.html) · [profile](tools/debugger/coverage.out) |
| `tools/expr2mesh` | 90.1% | 319 / 354 | [source HTML (download)](tools/expr2mesh/coverage.html) · [profile](tools/expr2mesh/coverage.out) |

## Packages

| Package | Coverage | Statements |
|---|---|---|
| `export/d2` | 98.6% | 72 / 73 |
| `export/dot` | 93.5% | 100 / 107 |
| `export/internal/cmd/showcase` | 0.0% | 0 / 94 |
| `export/internal/doc` | 97.3% | 36 / 37 |
| `export/json` | 100.0% | 9 / 9 |
| `export/mermaid` | 98.8% | 79 / 80 |
| `export/plantuml` | 98.8% | 79 / 80 |
| `export/three` | 97.4% | 75 / 77 |
| `export/yaml` | 88.2% | 15 / 17 |
| `plugins/autowire` | 100.0% | 37 / 37 |
| `plugins/cron` | 100.0% | 85 / 85 |
| `plugins/feed` | 100.0% | 68 / 68 |
| `plugins/profiler` | 99.6% | 235 / 236 |
| `plugins/statestore` | 96.6% | 144 / 149 |
| `plugins/statestore/statestoretest` | 87.9% | 94 / 107 |
| `plugins/statestore-files` | 84.7% | 50 / 59 |
| `plugins/typecheck` | 100.0% | 28 / 28 |
| `tools/debugger` | 92.8% | 220 / 237 |
| `tools/expr2mesh` | 90.1% | 319 / 354 |

