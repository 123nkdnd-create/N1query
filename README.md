# QuerySentinel

[![CI](https://github.com/123nkdnd-create/N1query/actions/workflows/ci.yml/badge.svg)](https://github.com/123nkdnd-create/N1query/actions/workflows/ci.yml)

QuerySentinel is a PostgreSQL wire-protocol proxy that detects anomalous query-pattern traffic with a per-pattern adaptive baseline. It sits in front of PostgreSQL, inspects raw `Q` and `P` messages, normalizes query patterns, and triggers telemetry when an adaptive threshold suggests a real N+1 cascade rather than ordinary traffic variance.

## System overview

Modern ORMs often generate repeated, parameterized queries that look harmless individually but create a burst pattern when serialized by an application loop. QuerySentinel acts as a transparent guardrail by normalizing query signatures and tracking a rolling baseline for each pattern.

The proxy forwards traffic while it inspects PostgreSQL query messages. Redis stores the current one-second bucket and each normalized pattern's EWMA baseline. MongoDB stores alert history and the Node.js telemetry service exposes the dashboard API. The React dashboard visualizes the current detector state, threshold, confidence, and human-readable reasoning.

## Architecture and data flow

```mermaid
flowchart LR
    Client[PostgreSQL client] -->|5432| Proxy[Go QuerySentinel proxy]
    Proxy -->|PostgreSQL wire protocol| Postgres[(PostgreSQL demo instance)]
    Proxy -->|EWMA state and atomic detection| Redis[(Redis)]
    Proxy -->|Anomaly alert with reasoning| Telemetry[Node.js telemetry API]
    Telemetry -->|MONGO_URI| Mongo[(MongoDB)]
    Browser[Browser] -->|HTTP 8080| Dashboard[React dashboard + Nginx]
    Dashboard -->|/api reverse proxy| Telemetry
```

The stack is intentionally split into independent services:

1. TCP proxy in Go listens on port 5432 and forwards traffic to PostgreSQL while inspecting query metadata.
2. Query normalization strips literal values and preserves the structural pattern so repeated calls to the same endpoint become one signature.
3. Redis maintains per-pattern rolling windows and exponentially weighted baselines for anomaly detection.
4. The telemetry API stores alert events and exposes JSON for the dashboard.
5. The React dashboard shows telemetry, thresholds, and deviation reasoning in near real time.

## Why this differs from static-threshold monitors

Static rules like "more than 20 identical queries in one second" are easy to explain, but they do not adapt to each workload. A naturally noisy endpoint can trigger false positives while a low-volume but dangerous pattern may remain hidden.

QuerySentinel learns each normalized query pattern's own baseline from completed one-second buckets. It maintains an exponentially weighted moving average and variance, then compares the current bucket with an adaptive threshold built from both baseline level and deviation. Cold-start buckets are observed without alerting until enough history exists, and each alert includes the observed count, baseline mean, standard deviation, sample count, threshold, deviation score, and an explanation.

## Performance and deployment goals

The design targets transparent middleware behavior:

- proxy overhead stays low while preserving throughput
- telemetry is asynchronous so database traffic is not blocked by I/O
- alerting is pattern-aware rather than global and static
- end-to-end detection can be validated with a Docker stack and load tests

## Setup

Requirements:

- Docker Desktop or Docker Engine with Compose v2
- Go 1.22+ for local test or build workflows
- Node.js 18+ for the telemetry service and dashboard

Start the complete stack:

```bash
docker compose up --build -d
```

Services and local endpoints:

| Service | Endpoint |
| --- | --- |
| Dashboard | http://localhost:8080 |
| QuerySentinel proxy | localhost:5432 |
| Demo PostgreSQL | localhost:55432 |
| Telemetry API | Internal Compose service on telemetry:5000 |

Demo PostgreSQL credentials are `demo` / `demo`, database `demo`. The published Postgres port is `55432` to avoid clashes with a local PostgreSQL installation on 5433.

Stop the stack while preserving database volumes:

```bash
docker compose down
```

## CI

Every push and pull request runs the Go race-enabled test suite, the core `golangci-lint` analyzers, and a Docker build for the proxy image.

## Load tests

The project includes a k6-based comparison harness for direct PostgreSQL traffic versus proxy traffic. Build the custom k6 binary once with xk6:

```bash
xk6 build --with github.com/grafana/xk6-sql@v1.2.2 --with github.com/grafana/xk6-sql-driver-postgres@v0.3.1 --output k6-sql
```

Then run the comparison suite:

```bash
K6_BIN=./k6-sql node load-tests/compare.js
```

On Windows PowerShell:

```powershell
$env:K6_BIN = ".\k6-sql.exe"
node load-tests/compare.js
```

The runner exercises 10, 50, 100, and 500 concurrent VUs, waits for baseline learning, then injects repeated literal-ID lookups that normalize to one N+1 pattern. It writes JSON summaries under `load-tests/results/` and prints p50/p95/p99 latency, throughput, proxy overhead, query errors, and observed telemetry alerts.

## Load test results

The local matrix below used persistent per-VU connections, a 3-second ramp, a 1-second steady phase, `N1_RATE=0.05`, and `N1_QUERIES=100`.

| Concurrent VUs | Direct p50 / p95 / p99 | Proxy p50 / p95 / p99 | p50 / p95 / p99 overhead | Direct QPS | Proxy QPS | Proxy errors | Alerts observed |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 10 | 2 / 4 / 5 ms | 3 / 6 / 9 ms | +1 / +2 / +4 ms | 2,354 | 904 | 0% | 0 |
| 50 | 4 / 11 / 16 ms | 5 / 17 / 24 ms | +1 / +6 / +8 ms | 5,345 | 2,631 | 0% | 79 |
| 100 | 7 / 19 / 27 ms | 7 / 28 / 44 ms | +0 / +9 / +17 ms | 6,483 | 2,872 | 0% | 0 |
| 500 | 17 / 91 / 1,085 ms | 26 / 529 / 1,802 ms | +9 / +438 / +717 ms | 4,204 | 2,044 | 15.15% | 0 |

The 500-VU row shows capacity pressure on the basic VM rather than a clean throughput target: PostgreSQL and the proxy began rejecting or timing out connections under that load. The 10-VU smoke run completed with 0% query errors and observed N+1 telemetry alerts, confirming the end-to-end detection path.

More load-test options and scenario details are documented in [load-tests/README.md](load-tests/README.md).

## Planned enhancements

- native AST parsing to replace regex-based pattern normalization with deterministic PostgreSQL parser output
- active circuit breaking to terminate excessive workloads before they destabilize the database
- dynamic connection pooling for better downstream utilization
- broader telemetry and alerting views for on-call investigation
