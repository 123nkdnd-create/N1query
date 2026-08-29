package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestNormalizeSQL(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{
			name:  "empty query",
			query: "",
			want:  "",
		},
		{
			name:  "trims and lowercases SQL",
			query: "  SELECT * FROM users WHERE id = 42  ",
			want:  "select * from users where id = ?",
		},
		{
			name:  "replaces numbers inside a query",
			query: "SELECT * FROM items WHERE id IN (1, 22, 333)",
			want:  "select * from items where id in (?, ?, ?)",
		},
		{
			name:  "replaces quoted strings before their contents are inspected",
			query: "SELECT * FROM users WHERE name = 'Alice 7' AND age = 30",
			want:  "select * from users where name = ? and age = ?",
		},
		{
			name:  "preserves numbers embedded in identifiers",
			query: "SELECT column2 FROM table_42 WHERE id2 = 9",
			want:  "select column2 from table_42 where id2 = ?",
		},
		{
			name:  "handles decimals and signed numbers as currently defined",
			query: "SELECT 3.14, -7, +8",
			want:  "select ?.?, -?, +?",
		},
		{
			name:  "handles an unterminated string without panicking",
			query: "SELECT 'unfinished 42",
			want:  "select 'unfinished ?",
		},
		{
			name:  "handles newlines and tabs",
			query: "\nSELECT\t*\nFROM users\nWHERE id = 5\n",
			want:  "select\t*\nfrom users\nwhere id = ?",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := normalizeSQL(test.query); got != test.want {
				t.Fatalf("normalizeSQL(%q) = %q, want %q", test.query, got, test.want)
			}
		})
	}
}

func newTestRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()

	server := miniredis.RunT(t)
	previous := rdb
	rdb = redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		rdb.Close()
		rdb = previous
	})
	return server
}

func TestDetectNPlusOneColdStart(t *testing.T) {
	server := newTestRedis(t)
	query := "SELECT * FROM users WHERE id = 101"
	key := normalizeSQL(query)

	detectNPlusOne(query)

	got, err := server.Get(key)
	if err != nil || got != "1" {
		t.Fatalf("cold-start count = %q, want %q", got, "1")
	}
	if ttl := server.TTL(key); ttl <= 0 || ttl > 2*time.Second {
		t.Fatalf("cold-start TTL = %s, want a value in (0, 2s]", ttl)
	}

	server.FastForward(2 * time.Second)
	if server.Exists(key) {
		t.Fatalf("key %q still exists after the one-second window", key)
	}
}

func TestDetectNPlusOneConcurrentAccess(t *testing.T) {
	server := newTestRedis(t)
	query := "SELECT * FROM users WHERE id = 202"
	key := normalizeSQL(query)
	const calls = 64
	now := time.Unix(100, 0)

	var waitGroup sync.WaitGroup
	waitGroup.Add(calls)
	for index := 0; index < calls; index++ {
		go func() {
			defer waitGroup.Done()
			adaptiveAnomaly(key, now)
		}()
	}
	waitGroup.Wait()

	got, err := server.Get(key)
	if err != nil || got != "64" {
		t.Fatalf("concurrent count = %q, want %q", got, "64")
	}
	if ttl := server.TTL(key); ttl <= 0 || ttl > 2*time.Second {
		t.Fatalf("concurrent TTL = %s, want a value in (0, 2s]", ttl)
	}

	if err := rdb.Get(context.Background(), key).Err(); err != nil {
		t.Fatalf("Redis lookup after concurrent updates failed: %v", err)
	}
}

func recordPattern(t *testing.T, pattern string, now time.Time, count int) bool {
	t.Helper()

	detected := false
	for index := 0; index < count; index++ {
		if adaptiveAnomaly(pattern, now) {
			detected = true
		}
	}
	return detected
}

func seedBaseline(t *testing.T, pattern string, count int) {
	t.Helper()
	base := time.Unix(100, 0)
	recordPattern(t, pattern, base, count)
	recordPattern(t, pattern, base.Add(adaptiveWindow), count)
	recordPattern(t, pattern, base.Add(2*adaptiveWindow), 1)
}

func TestAdaptiveAnomalyColdStart(t *testing.T) {
	newTestRedis(t)
	pattern := "select * from users where id = ?"

	if detected := recordPattern(t, pattern, time.Unix(100, 0), 100); detected {
		t.Fatal("cold start incorrectly reported an anomaly without baseline history")
	}
}

func TestAdaptiveAnomalyLegitimateTrafficSpike(t *testing.T) {
	newTestRedis(t)
	pattern := "select * from products where category_id = ?"
	seedBaseline(t, pattern, 10)

	if detected := recordPattern(t, pattern, time.Unix(103, 0), 20); detected {
		t.Fatal("legitimate 2x traffic spike incorrectly reported an anomaly")
	}
}

func TestAdaptiveAnomalyNPlusOneCascade(t *testing.T) {
	newTestRedis(t)
	pattern := "select * from orders where user_id = ?"
	seedBaseline(t, pattern, 10)

	if detected := recordPattern(t, pattern, time.Unix(103, 0), 40); !detected {
		t.Fatal("4x N+1 cascade was not reported as an anomaly")
	}
}

func TestAdaptiveAnalysisIncludesReasoning(t *testing.T) {
	newTestRedis(t)
	pattern := "select * from invoices where account_id = ?"
	seedBaseline(t, pattern, 10)

	var analysis anomalyAnalysis
	for index := 0; index < 40; index++ {
		candidate := adaptiveAnalysis(pattern, time.Unix(103, 0))
		if candidate.Flagged {
			analysis = candidate
		}
	}

	if !analysis.Flagged {
		t.Fatal("expected adaptive analysis to flag the cascade")
	}
	if analysis.BaselineMean <= 0 || analysis.Threshold <= analysis.BaselineMean || analysis.DeviationScore <= 0 {
		t.Fatalf("analysis lacks useful reasoning: %+v", analysis)
	}
}
