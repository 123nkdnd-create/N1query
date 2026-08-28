package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var rdb *redis.Client

// Pre-compile regexes for high performance normalization
var (
	numRegex = regexp.MustCompile(`\b\d+\b`)
	strRegex = regexp.MustCompile(`'[^']*'`)
)

func main() {
	// Your Upstash Redis connection
	opt, err := redis.ParseURL("rediss://default:gQAAAAAAAyLvAAIgcDJhN2M3ZThkMjlkMTA0NmQ1YjBiMmFhYTY3OTI5MDQ1Yg@polite-reptile-205551.upstash.io:6379")
	if err != nil {
		log.Fatalf("Failed to parse Redis URL: %v", err)
	}
	rdb = redis.NewClient(opt)

	// Verify Redis connection on startup
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		log.Fatalf("Failed to connect to Redis: %v", err)
	}
	log.Println("Connected to Upstash Redis successfully.")

	listener, err := net.Listen("tcp", ":5432")
	if err != nil {
		log.Fatalf("Proxy failed to start: %v", err)
	}
	log.Println("Database Proxy running on :5432. Forwarding to :5433...")

	for {
		clientConn, err := listener.Accept()
		if err != nil {
			continue
		}
		go handleConnection(clientConn)
	}
}

func handleConnection(clientConn net.Conn) {
	defer clientConn.Close()

	// Connect to local native Postgres on 5433
	dbConn, err := net.Dial("tcp", "localhost:5433")
	if err != nil {
		log.Println("DB connection failed (make sure native Postgres is running on 5433):", err)
		return
	}
	defer dbConn.Close()

	go io.Copy(clientConn, dbConn) // Stream DB responses back to Client

	buffer := make([]byte, 4096)
	for {
		n, err := clientConn.Read(buffer)
		if err != nil {
			return
		}

		// Postgres Wire Protocol: 'Q' is Simple Query message
		if n > 5 && buffer[0] == 'Q' {
			rawSQL := string(bytes.Trim(buffer[5:n], "\x00"))
			go detectNPlusOne(rawSQL)
		}

		dbConn.Write(buffer[:n]) // Forward Client request to DB
	}
}

// Lightweight Pure-Go SQL Normalizer
func normalizeSQL(query string) string {
	q := strRegex.ReplaceAllString(query, "?")
	q = numRegex.ReplaceAllString(q, "?")
	return strings.TrimSpace(strings.ToLower(q))
}

func detectNPlusOne(query string) {
	normalizedSQL := normalizeSQL(query)

	ctx := context.Background()
	
	// Sliding window tracking in Redis (1-second expiration)
	count, err := rdb.Incr(ctx, normalizedSQL).Result()
	if err == nil && count == 1 {
		rdb.Expire(ctx, normalizedSQL, 1*time.Second)
	}

	// Threshold: 20 similar queries in 1 second triggers an alert
	if count == 20 {
		log.Printf("N+1 CASCADE DETECTED: %s", normalizedSQL)
		sendTelemetry(normalizedSQL)
	}
}

func sendTelemetry(sql string) {
	payload := map[string]interface{}{
		"query_structure": sql,
		"timestamp":       time.Now(),
	}
	jsonData, _ := json.Marshal(payload)
	// Send to Node.js API (fails silently if Node isn't running yet)
	http.Post("http://localhost:5000/api/alerts", "application/json", bytes.NewBuffer(jsonData))
}