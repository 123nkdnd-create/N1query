import sql from 'k6/x/sql';
import postgres from 'k6/x/sql/driver/postgres';
import http from 'k6/http';
import { Counter, Rate, Trend } from 'k6/metrics';
import { check } from 'k6';
import { sleep } from 'k6';

const target = __ENV.TARGET || 'proxy';
const connections = Number(__ENV.CONNECTIONS || 10);
const n1Rate = Number(__ENV.N1_RATE || 0.05);
const n1Queries = Number(__ENV.N1_QUERIES || 300);
const n1StartAfter = Number(__ENV.N1_START_AFTER || 20);
const telemetryURL = __ENV.TELEMETRY_URL || 'http://127.0.0.1:8080';
const duration = __ENV.DURATION || '60s';
const warmup = __ENV.WARMUP || '15s';
const dsn = __ENV.DATABASE_URL || (target === 'direct'
  ? 'postgres://demo:demo@127.0.0.1:55432/demo?sslmode=disable'
  : 'postgres://demo:demo@127.0.0.1:5432/demo?sslmode=disable');

export const options = {
  scenarios: {
    postgres_traffic: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: warmup, target: connections },
        { duration, target: connections },
        { duration: '10s', target: 0 },
      ],
      gracefulRampDown: '5s',
    },
  },
  thresholds: {
    query_latency: ['p(95)<1000'],
    query_errors: ['rate<0.05'],
  },
  summaryTrendStats: ['avg', 'min', 'med', 'max', 'p(50)', 'p(90)', 'p(95)', 'p(99)'],
};

const queryLatency = new Trend('query_latency');
const queryCount = new Counter('queries_total');
const queryErrors = new Rate('query_errors');
const n1Injections = new Counter('n1_injections');
const n1AlertsObserved = new Rate('n1_alerts_observed');

let db;
const vuStartedAt = Date.now();

export function setup() {
  db = sql.open(postgres, dsn);
  db.exec(`
    CREATE TABLE IF NOT EXISTS demo_users (
      id INTEGER PRIMARY KEY,
      name TEXT NOT NULL,
      email TEXT NOT NULL
    )
  `);
  db.exec(`
    INSERT INTO demo_users (id, name, email)
    VALUES (1, 'demo user', 'demo@example.com')
    ON CONFLICT (id) DO NOTHING
  `);
  db.exec(`
    CREATE TABLE IF NOT EXISTS demo_orders (
      id SERIAL PRIMARY KEY,
      user_id INTEGER NOT NULL,
      total NUMERIC NOT NULL DEFAULT 0,
      created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    )
  `);
  db.exec(`
    CREATE TABLE IF NOT EXISTS demo_products (
      id SERIAL PRIMARY KEY,
      category_id INTEGER NOT NULL,
      name TEXT NOT NULL DEFAULT 'demo product',
      price NUMERIC NOT NULL DEFAULT 0
    )
  `);
  db.close();
}

function timedQuery(query, params) {
  const started = Date.now();
  let rows;
  let failed = false;
  try {
    if (!db) db = sql.open(postgres, dsn);
    rows = params === undefined ? db.query(query) : db.query(query, params);
  } catch (error) {
    failed = true;
    console.error(`Postgres query failed (${target}): ${error}`);
  } finally {
  }

  queryLatency.add(Date.now() - started, { target, query: queryName(query) });
  queryCount.add(1, { target });
  queryErrors.add(failed, { target });
  check(rows, { 'query completed': value => !failed && value !== undefined });
  return rows;
}

function queryName(query) {
  if (query.includes('demo_users')) return 'user_lookup';
  if (query.includes('orders')) return 'recent_orders';
  return 'product_lookup';
}

function normalTraffic() {
  const userID = Math.floor(Math.random() * 1000) + 1;
  const operation = Math.random();
  if (operation < 0.5) {
    timedQuery(`SELECT id, name, email FROM demo_users WHERE id = ${userID}`);
  } else if (operation < 0.8) {
    timedQuery('SELECT id, total FROM demo_orders WHERE user_id = $1 ORDER BY created_at DESC LIMIT 10', userID);
  } else {
    timedQuery('SELECT id, name, price FROM demo_products WHERE category_id = $1 LIMIT 20', Math.floor(Math.random() * 10) + 1);
  }
}

function injectNPlusOne() {
  n1Injections.add(1, { target });
  const injectionStarted = Date.now();
  for (let index = 0; index < n1Queries; index += 1) {
    // Vary the literal so normalization groups these requests into one pattern.
    timedQuery(`SELECT id, name, email FROM demo_users WHERE id = ${index + 1}`);
  }
  n1AlertsObserved.add(observeN1Alert(injectionStarted), { target });
}

function observeN1Alert(injectionStarted) {
  if (target !== 'proxy') return false;

  // Telemetry is sent asynchronously by the proxy, so allow a short delivery window.
  for (let attempt = 0; attempt < 5; attempt += 1) {
    const response = http.get(`${telemetryURL}/api/alerts`);
    if (response.status === 200) {
      const alerts = response.json();
      if (alerts.some(alert => alert.query_structure.includes('demo_users')
        && new Date(alert.timestamp).getTime() >= injectionStarted - 1000)) {
        return true;
      }
    }
    sleep(0.1);
  }
  return false;
}

export default function () {
  const injectionEnabled = Date.now() - vuStartedAt >= n1StartAfter * 1000;
  if (injectionEnabled && Math.random() < n1Rate) {
    injectNPlusOne();
  } else {
    normalTraffic();
  }
}

export function teardown() {
  if (db) db.close();
}
