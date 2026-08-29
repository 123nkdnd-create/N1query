# PostgreSQL Load Tests

These scripts use a k6 binary built with the [`xk6-sql`](https://github.com/grafana/xk6-sql) and [`xk6-sql-driver-postgres`](https://github.com/grafana/xk6-sql-driver-postgres) extensions.

Build the custom binary once, start the demo stack, then run:

```bash
xk6 build --with github.com/grafana/xk6-sql@v1.2.2 --with github.com/grafana/xk6-sql-driver-postgres@v0.3.1 --output k6-sql
```

Then run:

```bash
node load-tests/compare.js
```

The runner executes direct PostgreSQL and proxy targets at 10, 50, 100, and 500 VUs. Each run warms up for 15 seconds, runs the configured steady-state duration, and injects N+1 bursts at the configured rate. Results are written to `load-tests/results/` and printed as a table and JSON.

Useful environment variables:

- `DURATION=60s`: steady-state duration per run.
- `WARMUP=15s`: ramp-up duration.
- `N1_RATE=0.05`: probability that an iteration injects an N+1 burst.
- `N1_QUERIES=300`: repeated queries per burst.
- `N1_START_AFTER=20`: seconds each VU sends baseline traffic before injection begins.
- `OUTPUT_DIR=load-tests/results`: result directory.
- `K6_BIN=k6`: k6 executable; set this to `./k6-sql.exe` for the custom Windows binary.

The proxy target is `127.0.0.1:5432`; the direct baseline is `127.0.0.1:55432`. The injected queries use varying literal IDs that normalize to one query pattern, allowing the adaptive detector to learn normal traffic and identify a cascade. Proxy runs also report `n1_alerts_observed`, based on matching alerts returned through the dashboard API at `127.0.0.1:8080`; direct runs should report zero.
