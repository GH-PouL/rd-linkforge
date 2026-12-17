# Linkforge

A URL shortener with real-time click analytics, built incrementally as the course project for **Golang for developers**.

The design is specified in the project TDD; this repository is the skeleton it describes.


## Current state

**Milestones M1–M8 are implemented.**

- M1: Base62 codec, Link model and in-memory store.
- M2: Shortener service with Shorten, Resolve, List and Delete operations.
- M3: Context cancellation, configurable first link ID, environment
  configuration, JSONL/CSV file I/O and operator CLI.
- M4: Generic LRU cache, trie, TopK heap, random Base62 short-code
  generator, cache integration and benchmarks.
- M5: Concurrent click ingestion pipeline, worker pool,
  analytics counters and concurrency-safe LRU cache.
- M6: TCP resolver, graceful shutdown, network client
  and multi-stage Docker image running as a non-root user.
- M7: PostgreSQL stores for links and users, MongoDB storage
  for raw click events, database-assigned IDs, concurrency-safe
  short-code generator and Docker Compose integration.
- M8: REST API, bcrypt authentication, JWT authorization,
  OpenAPI documentation, LRU cache TTL and full service integration.

The remaining milestones are under development.


## Layout

```
cmd/
  linkforged/    service binary                                        M6–M8
  linkctl/                  operator CLI                               M3 / M6

pkg/                        reusable libraries — a separate Go module
  cache/                    concurrency-safe LRU cache with TTL        M4–M8
  trie/     Trie            prefix index for alias autocomplete        M4
  topk/     TopK            top-N ranking using a bounded heap          M4
  shortid/  CodeGenerator   concurrency-safe Base62 code generator      M4 / M7

internal/                   application code
  base62/                   base62 encode/decode                        M1
  store/                    in-memory link store                        M1
    postgres/               PostgreSQL link and user stores             M7
    mongodb/                MongoDB raw click store                     M7
  link/     Store           link persistence contract                   M1 / M7
            Shortener       domain service behind every transport       M2
            CodeGenerator   short-code generation contract              M7
  click/    Ingester        non-blocking click submission               M5
            Store           append-only raw event persistence           M7
            Aggregator      time series and top-N queries               M5
            Publisher       fan-out to live WebSocket subscribers       M9
  auth/     Issuer          access token minting                        M8
            Verifier        token validation for middleware             M8
            UserStore       account persistence                         M7
  transport/
            Server          uniform listener lifecycle                  M6 / M8
    tcp/                    TCP resolver implementation                 M6
    rest/                   REST API and OpenAPI                        M8
  config/   Loader          environment-only configuration              M3
  observability/Metrics     counters and histograms                     M10
  linkio/                   text, JSONL and CSV import/export           M3

Dockerfile                  multi-stage service image                   M6
compose.yaml                PostgreSQL, MongoDB and application         M7
go.work                     Go workspace
```

The `pkg/` tree is a second module so that reusable libraries stay free of any dependency on application code; `go.work` ties the two together for local development.


## Design rules

These hold for every milestone.

1. **Interfaces are declared by the consumer.** `link.Store` lives in `internal/link` because the shortener is what needs it — not beside any implementation. Constructors return concrete types.
2. **The dependency arrow points inwards.** `internal/link` and `internal/click` may not import a transport or a storage package.
3. **Analytics never blocks a redirect.** `Ingester.Submit` drops events under saturation rather than applying backpressure.
4. **Every listener shares one lifecycle contract**, which is what makes a single coordinated graceful shutdown possible.


## Working on it

```bash
make            # vet, lint and test — the same gates CI runs
make build
make test
make cover
make bench
```

Requires Go 1.25+. Linting uses [golangci-lint](https://golangci-lint.run) (`brew install golangci-lint`).


## Milestones

| # | Lessons | Scope |
|---|---|---|
| M0 | 1 | Toolchain, module layout, CI |
| M1 | 2–3 | base62 codec, `Link` model, in-memory store |
| M2 | 4–5 | Methods, interfaces, generics, error values |
| M3 | 6–7 | Files and `context`, CLI, `slog`, tests |
| M4 | 8–9 | Own hash table, LRU, trie, top-N heap |
| M5 | 10–11 | Ingestion pipeline, worker pool, synchronisation |
| M6 | 12–13 | TCP resolver, graceful shutdown, Docker |
| M7 | 14 | PostgreSQL and MongoDB stores |
| M8 | 15–16 | `net/http` first, then a framework; REST and Swagger |
| M9 | 17–19 | Validation, JWT and middleware, WebSockets |
| M10 | 20–21 | Production hardening and project defence |


## Shortener Service

The Shortener service provides four operations:

- `Shorten` — creates a short link with a generated code or custom alias.
- `Resolve` — retrieves a link by code and checks its expiration.
- `List` — lists links by owner with cursor-based pagination.
- `Delete` — removes a link after verifying ownership.

The service uses the `link.Store` interface with in-memory and
PostgreSQL implementations. When a code generator is configured,
the generator supplies the short code and the database assigns
the link ID. The original sequential-ID mode remains supported.


## Testing

Run all tests in both modules with the race detector:

```bash
go test -race -p 1 ./...
go test -race ./pkg/...
```

Database integration tests are skipped when their LF_TEST
environment variables are not set.

The `-p 1` flag prevents PostgreSQL integration tests in
different packages from interfering with each other.


## Complexity

| Structure | Operation | Average | Worst case |
|---|---|---|---|
| LRU | Get | O(1) | O(n) |
| LRU | Put | O(1) | O(n) |
| Trie | Insert | O(L) | O(L) |
| Trie | WithPrefix | O(L + k·W) | O(L + 256·m + S) |
| TopK | Add | O(log N) | O(log N) |
| TopK | Result | O(N log N) | O(N log N) |

Here, n is the number of stored entries, L is the length of a word or prefix, k is the number of returned words, W is the average length of a returned word's suffix, S is the total work required to traverse the matching subtree, and N is the heap capacity.

LRU.Get remains O(1) on average even though it updates the usage order. A hash map locates the entry, and a doubly linked list moves it to the front in constant time without scanning other entries.


## Benchmarks

Benchmarks were run on Windows (amd64) with an AMD Ryzen 7 5800X 8-Core Processor.

Command:

```bash
make bench
```

Results:

```text
BenchmarkLRUGet-16            122433163       9.752 ns/op       0 B/op       0 allocs/op
BenchmarkTrieWithPrefix-16       106575       11287 ns/op     664 B/op      16 allocs/op
```

The LRU cache hit requires no heap allocations and takes about 9.8 ns per operation. Trie prefix search takes about 11.3 microseconds and allocates memory to build the returned strings and slice.

The Trie benchmark uses approximately 10,000 words and requests up to 10 matching results.


## Operator CLI

The `linkctl` command supports five subcommands.


### Version

```bash
go run ./cmd/linkctl version
go run ./cmd/linkctl import -in urls.txt -db links.jsonl
go run ./cmd/linkctl export -db links.jsonl
go run ./cmd/linkctl export -db links.jsonl -out links.csv
go run ./cmd/linkctl config

go test ./...
go vet ./...
go test -cover ./internal/config ./internal/linkio ./cmd/linkctl
```


## Concurrency

- A single owner goroutine owns all analytics counters.
- Other goroutines communicate with it through a request channel.
- Pipeline uses an RWMutex to protect its lifecycle state and queue closure.
- Submit takes a read lock to allow concurrent submissions while preventing queue closure during a send.
- Shutdown takes the write lock, stops accepting events and closes the queue.
- Workers drain the queue, flush their remaining batches and terminate.
- If the shutdown deadline expires, the pipeline cancels its internal context.
- LRU uses a single Mutex because even Get modifies the usage order.


## TCP resolver and Docker

The TCP resolver listens on port 7070 and handles concurrent client connections.

| Request | Response |
|---|---|
| `PING` | `PONG` |
| `RESOLVE <code>` | `OK <target>` or `ERR not_found` |
| `QUIT` | Closes the connection |
| Invalid command | `ERR bad_request` |
| Line over 4096 bytes | `ERR line_too_long` |
| Internal error | `ERR internal` |

```bash
docker compose up -d --build --wait
docker compose logs app
go run ./cmd/linkctl resolve hello1
docker compose stop app
docker compose logs app
```

On SIGTERM, the HTTP and TCP listeners stop accepting new
connections and complete active requests. The click pipeline
then drains its queue, the counters stop, and the database
connections are closed.


## Databases

PostgreSQL 16 stores persistent links and user accounts.
MongoDB 7 stores append-only raw click events with automatic expiration.

- `users`: UUID primary key and unique index on `lower(email)`.
- `links`: bigserial primary key, unique code and composite index on `(owner_id, id)`.
- `clicks`: compound index on `(code, ts)` and a 90-day TTL index on `ts`.
- Database schemas and indexes are created idempotently.

Start the databases and run integration tests (PowerShell):

```powershell
docker compose up -d --wait postgres mongo
$env:LF_TEST_PG_DSN = "postgres://postgres:linkforge@localhost:5432/linkforge"
$env:LF_TEST_MONGO_URI = "mongodb://localhost:27017"
go test -race -cover -p 1 ./...
go test -race ./pkg/...
```

Start the complete service:

```bash
docker compose up -d --build --wait
```

Database integration tests must use dedicated development databases.


## REST API and Authentication (HW8)

The HTTP server listens on port 8080 alongside the TCP resolver
on port 7070.

- Passwords are hashed with bcrypt (cost 12).
- Access tokens are signed with HS256 and expire after 15 minutes.
- The LRU cache uses a five-minute TTL with lazy expiration.
- Redirects submit click events asynchronously to the MongoDB pipeline.
- Click statistics are maintained by in-memory counters.
- Raw click events persist across restarts; counters start from zero.

### HTTP endpoints

| Method | Endpoint | Authentication |
|---|---|---|
| GET | `/healthz` | No |
| GET | `/readyz` | No |
| GET | `/openapi.yaml` | No |
| POST | `/api/v1/auth/register` | No |
| POST | `/api/v1/auth/login` | No |
| POST | `/api/v1/links` | Bearer JWT |
| GET | `/api/v1/links` | Bearer JWT |
| GET | `/api/v1/links/{code}` | Bearer JWT |
| DELETE | `/api/v1/links/{code}` | Bearer JWT |
| GET | `/api/v1/links/{code}/stats` | Bearer JWT |
| GET | `/api/v1/stats/top` | Bearer JWT |
| GET | `/{code}` | No |

### Quick start

```bash
docker compose up -d --build --wait
```

The OpenAPI specification is available at
http://localhost:8080/openapi.yaml.

Validate the specification:

```bash
docker run --rm -v "$PWD/internal/transport/rest/openapi.yaml:/spec.yaml:ro" openapitools/openapi-generator-cli validate -i /spec.yaml
```

### Coverage

| Package | Coverage | Required |
|---|---:|---:|
| pkg/cache | 96.9% | 85% |
| internal/auth | 94.3% | 80% |
| internal/transport/rest | 96.9% | 80% |
| cmd/linkforged | 80.1% | 60% |

Integration tests must use dedicated development databases
because they remove existing test data.


## Course project — final demo

LinkForge is a modular Go service for URL shortening and real-time click
analytics. It integrates REST, TCP, WebSocket, PostgreSQL, MongoDB,
JWT authentication, a concurrent TTL cache, and Prometheus metrics.

### Start

```sh
docker compose up -d --build --wait
```

| Endpoint | Purpose |
|---|---|
| http://localhost:8080/api/docs | Swagger UI |
| http://localhost:8080/openapi.yaml | OpenAPI specification |
| http://localhost:8080/healthz | Liveness |
| http://localhost:8080/readyz | Database readiness |
| ws://localhost:8080/ws/live | Authenticated live click events |
| localhost:7070 | TCP resolver |
| http://localhost:6060/metrics | Prometheus metrics |
| http://localhost:6060/debug/pprof/ | Go profiling |

The admin port is published only on the host loopback interface.

### Demo scenario

1. Open Swagger UI, register a user, and log in.
2. Authorize using the returned JWT access token.
3. Create links with generated codes and custom aliases.
4. Verify alias conflicts (409) and validation errors (400).
5. Connect to `/ws/live` with an `Authorization: Bearer <token>` header.
6. Follow a short link and observe the 302 response and live click event.
7. Verify 404 for an unknown code and 410 for an expired link.
8. Query hourly and daily statistics and top-N links.
9. Resolve a short code over TCP:

   ```
   go run ./cmd/linkctl resolve <code>
   ```

10. Demonstrate the operator CLI file import/export commands.
11. Inspect Prometheus metrics and pprof.
12. Stop the application and observe graceful shutdown:

    ```
    docker compose stop app
    docker compose logs app
    ```

### Integration tests and coverage

Start PostgreSQL and MongoDB without the application:

```sh
docker compose stop app
docker compose up -d --wait postgres mongo
```

For PowerShell:

```powershell
$env:LF_TEST_PG_DSN = "postgres://postgres:linkforge@localhost:5432/linkforge"
$env:LF_TEST_MONGO_URI = "mongodb://localhost:27017"

go test -race ./...
go test -race ./pkg/...
```

PostgreSQL integration test packages use isolated temporary schemas,
which prevent conflicts during concurrent package execution.

### Measured results

Local Docker Desktop environment, Linux/amd64 container, one cached
short link, 100 concurrent workers, 10-second benchmark.

```sh
hey -z 10s -c 100 -q 50 -disable-redirects http://localhost:8080/<code>
```

| Metric | Target | Measured |
|---|---:|---:|
| Internal statement coverage | 75% | **90.0%** |
| Pkg statement coverage | 90% | **97.9%** |
| Docker image size | < 20 MB | **15.9 MB** |
| Redirect throughput | 5,000 RPS | **4,980 RPS** |
| Redirect p99 latency | <= 5 ms | **3.5 ms** |

Average latency: 1.7 ms. All 49,824 responses were HTTP 302.

The image uses a multi-stage build, a non-root distroless runtime,
and UPX executable compression.

### Security and operational notes

- JWT authentication and owner-based authorization.
- Password hashing and redacted configuration secrets.
- Rate limiting for registration, login, and link creation.
- Public-target policy blocking obvious private and local addresses.
- Bounded, non-blocking WebSocket subscriber queues.
- Local-only administration endpoint.

The URL policy does not perform full DNS-based validation. Refresh
tokens and additional user roles remain future extensions. The
current LRU uses a mutex rather than sharding; the measured cached
redirect latency already meets the target. Swagger UI loads pinned
assets from a CDN and therefore requires internet access.
Development Compose credentials must not be reused in production.


### Coursework changes

[Full course project implementation diff](https://github.com/GH-PouL/rd-linkforge/compare/3d696bb...a38fe7c)

