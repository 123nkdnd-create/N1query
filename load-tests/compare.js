#!/usr/bin/env node

import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const levels = [10, 50, 100, 500];
const duration = process.env.DURATION || '60s';
const warmup = process.env.WARMUP || '15s';
const outputDirectory = process.env.OUTPUT_DIR || 'load-tests/results';
const script = join(import.meta.dirname, 'postgres.js');
const k6Binary = process.env.K6_BIN || 'k6';

mkdirSync(outputDirectory, { recursive: true });

function metric(summary, name) {
  const metricData = summary.metrics[name];
  return metricData?.values || metricData || {};
}

function run(target, connections) {
  const output = join(outputDirectory, `${target}-${connections}.json`);
  try {
    execFileSync(k6Binary, [
      'run',
      '--summary-export', output,
      script,
    ], {
      stdio: 'inherit',
      env: {
        ...process.env,
        TARGET: target,
        CONNECTIONS: String(connections),
        DURATION: duration,
        WARMUP: warmup,
      },
    });
  } catch (error) {
    if (!existsSync(output)) throw error;
    console.warn(`${target}-${connections} crossed a k6 threshold; retaining its summary`);
  }

  const summary = JSON.parse(readFileSync(output, 'utf8'));
  const latency = metric(summary, 'query_latency');
  const queries = metric(summary, 'queries_total');
  if (!Object.hasOwn(latency, 'p(50)')
    || !Object.hasOwn(latency, 'p(95)')
    || !Object.hasOwn(latency, 'p(99)')
    || !Object.hasOwn(queries, 'count')) {
    throw new Error(`Incomplete k6 summary for ${target}-${connections}`);
  }
  return {
    target,
    connections,
    p50_ms: latency['p(50)'],
    p95_ms: latency['p(95)'],
    p99_ms: latency['p(99)'],
    throughput_queries_per_second: queries.rate,
    query_count: queries.count,
    n1_injections: metric(summary, 'n1_injections').count || 0,
  };
}

const results = [];
for (const connections of levels) {
  results.push(run('direct', connections));
  results.push(run('proxy', connections));
}

const direct = new Map(results.filter(result => result.target === 'direct')
  .map(result => [result.connections, result]));
const comparison = results.map(result => {
  const baseline = direct.get(result.connections);
  return {
    ...result,
    overhead_p50_ms: result.p50_ms - baseline.p50_ms,
    overhead_p95_ms: result.p95_ms - baseline.p95_ms,
    overhead_p99_ms: result.p99_ms - baseline.p99_ms,
    throughput_change_percent: ((result.throughput_queries_per_second / baseline.throughput_queries_per_second) - 1) * 100,
  };
});

console.table(comparison);
console.log(JSON.stringify(comparison, null, 2));
