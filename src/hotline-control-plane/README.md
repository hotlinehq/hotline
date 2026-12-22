# The hotline-control-plane program

The control plane hands Hotline proxies their configs. It is being built: for now users can log in through its admin API. It keeps organizations and users in PostgreSQL, but no operation makes or changes them yet, apart from the first user. Why it is built this way: [docs/decisions/control-plane.md](../../docs/decisions/control-plane.md).

## Running it

It needs a PostgreSQL 18 database. `migrate` makes the tables in it, and brings them up to date before a new version starts; running it again changes nothing.

```
cd src/hotline-control-plane
export DATABASE_URL=postgres://hotline@127.0.0.1:5432/hotline
go run ./cmd migrate --database-url-env DATABASE_URL
go run ./cmd run --database-url-env DATABASE_URL
curl http://127.0.0.1:8090/readyz
```

`/livez` says the program runs. `/readyz` gives a 503 until the database answers and has its tables; each such call logs which is missing.

## The first user

`setup-code` prints a code that makes the server admin, the user who creates organizations. It works once, within 24 hours; a new one replaces it.

```
go run ./cmd setup-code --database-url-env DATABASE_URL
```

There is no page for it yet. Give the code to the admin API, in a file so that it stays off the command line, then log in:

```
curl http://127.0.0.1:8090/api/v1/setup -H 'Content-Type: application/json' -d @setup.json      # {"code":"...","email":"...","password":"..."}
curl -i http://127.0.0.1:8090/api/v1/session -H 'Content-Type: application/json' -d @login.json  # {"email":"...","password":"..."}
```

The login's reply sets a cookie, which `GET /api/v1/me` asks for. A browser sends it only over HTTPS, or to localhost.

## Flags

Every command takes one of the first two flags. The URL is no flag itself, as every user of the machine could read it there.

| Flag | Default | What it does |
| --- | --- | --- |
| `--database-url-env` | | the environment variable that holds the database's URL |
| `--database-url-file` | | the file that holds the database's URL |
| `--address` | `127.0.0.1:8090` | where the admin API listens |
| `--shutdown-timeout` | `25s` | how long a stop waits for the calls that are under way |

`run` stops on `SIGTERM` or `SIGINT`, at once on a second one, and logs JSON lines to standard error. When `OTEL_EXPORTER_OTLP_ENDPOINT` names an OpenTelemetry collector, such as `http://127.0.0.1:4318`, the log goes there too, over HTTP; [the other variables](https://opentelemetry.io/docs/specs/otel/protocol/exporter/) of OpenTelemetry's exporter work as well, but for the protocol: it is always HTTP. Exit codes: 0 done or stopped as asked, 1 failed, 2 wrong command line.

## Changing the database's tables

1. Add the next file to [`internal/postgres/schema`](internal/postgres/schema), such as `00003_links.sql`, starting with `-- +goose Up`. Never change a file that was released.
2. The version before must work with the new tables, and this version with the old ones, as both run during an update. Add a column in one release and need it in the next.
3. A command that runs in no transaction, such as `CREATE INDEX CONCURRENTLY`, gets a file of its own, starting with `-- +goose NO TRANSACTION`. When it fails, PostgreSQL may keep a broken index: drop that by hand before `migrate` runs again.

## The tests

There are two suites. `make test` needs no database: everything but the PostgreSQL adapter is tested on the store in memory (`internal/inmemory`). `make test-postgres` has the tests of the adapter, and of the program with a real database. They carry the build tag `postgres` and need a PostgreSQL 18 on port 54318, with the user `postgres` and no password. `make postgres` starts one in Docker, which keeps nothing once it stops:

```
make test
make postgres
make test-postgres
docker stop hotline-test-postgres
```

A run of `make test-postgres` makes a database with a random name and migrates it first, and each test gets a copy of it, so runs side by side do not collide. `make cover` counts both suites. In CI the workflow starts the PostgreSQL as a service.

## Adding an operation to the admin API

1. Write it in [`internal/adminapi/openapi.yaml`](internal/adminapi/openapi.yaml). Give it an `operationId`, a `summary`, its `security` (`[]` for none, `[{ session: [] }]` for users who are logged in), one reply and `default: { $ref: '#/components/responses/Problem' }`.
2. Run `make api-code` at the top of the repository. When the file holds a rule the templates do not know, it stops and the message says which.
3. Write a failing test in `internal/adminapi`, then the method the generated `Operations` interface asks for. To answer with an error the caller should read, return an `*operation.ProblemError`. Any other error becomes a 500 that tells the caller nothing, and goes to the log.

The templates are in `internal/operation/templates`, and `internal/operation/sampleapi` is a sample file that uses every rule they know, for the tests.
