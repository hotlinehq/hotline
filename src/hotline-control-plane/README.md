# The hotline-control-plane program

The control plane hands Hotline proxies their configs. It is being built: for now it serves the admin API with one operation, a health check. Why it is built this way: [docs/decisions/control-plane.md](../../docs/decisions/control-plane.md).

## Running it

```
cd src/hotline-control-plane
go run ./cmd run
curl http://127.0.0.1:8090/livez
```

| Flag | Default | What it does |
| --- | --- | --- |
| `--address` | `127.0.0.1:8090` | where the admin API listens |
| `--shutdown-timeout` | `25s` | how long a stop waits for the calls that are under way |

It stops on `SIGTERM` or `SIGINT`, at once on a second one, and logs JSON lines to standard error. Exit codes: 0 stopped as asked, 1 failed, 2 wrong command line.

## Adding an operation to the admin API

1. Write it in [`internal/adminapi/openapi.yaml`](internal/adminapi/openapi.yaml). Give it an `operationId`, a `summary`, its `security` (`[]` for none), one reply and `default: { $ref: '#/components/responses/Problem' }`.
2. Run `make api-code` at the top of the repository. When the file holds a rule the templates do not know, it stops and the message says which.
3. Write a failing test in `internal/adminapi`, then the method the generated `Operations` interface asks for. To answer with an error the caller should read, return an `*operation.ProblemError`. Any other error becomes a 500 that tells the caller nothing, and goes to the log.

The templates are in `internal/operation/templates`, and `internal/operation/sampleapi` is a sample file that uses every rule they know, for the tests.
