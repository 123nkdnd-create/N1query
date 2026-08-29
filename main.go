package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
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

const adaptiveWindow = time.Second

var adaptiveDetectorScript = redis.NewScript(`
local bucket = math.floor(tonumber(ARGV[1]) / tonumber(ARGV[2]))
local window = tonumber(ARGV[2])
local activeBucket = redis.call('GET', KEYS[2])
local count

if activeBucket ~= tostring(bucket) then
	local previousCount = redis.call('GET', KEYS[1])
	if activeBucket ~= false and previousCount ~= false then
		local previous = tonumber(previousCount)
		local samples = tonumber(redis.call('HGET', KEYS[3], 'samples'))
		local mean = tonumber(redis.call('HGET', KEYS[3], 'mean'))
		local variance = tonumber(redis.call('HGET', KEYS[3], 'variance'))
		local alpha = 0.2

		if samples == nil then
			redis.call('HSET', KEYS[3], 'mean', previous, 'variance', 0, 'samples', 1)
		else
			local delta = previous - mean
			mean = mean + alpha * delta
			variance = (1 - alpha) * (variance + alpha * delta * delta)
			redis.call('HSET', KEYS[3], 'mean', mean, 'variance', variance, 'samples', samples + 1)
		end
	end
	redis.call('SET', KEYS[1], 1, 'EX', math.max(2, window * 2))
	redis.call('SET', KEYS[2], bucket, 'EX', math.max(2, window * 2))
	count = 1
else
	count = redis.call('INCR', KEYS[1])
end

local samples = tonumber(redis.call('HGET', KEYS[3], 'samples')) or 0
local mean = tonumber(redis.call('HGET', KEYS[3], 'mean')) or 0
local variance = tonumber(redis.call('HGET', KEYS[3], 'variance')) or 0
local threshold = math.max(mean * 3, mean + 3 * math.sqrt(variance))
local deviation = 0
if variance > 0 then
	deviation = (count - mean) / math.sqrt(variance)
elseif mean > 0 then
	deviation = count / mean
end
if samples >= 2 and count > threshold then
	if redis.call('SET', KEYS[4], '1', 'NX', 'EX', math.max(2, window)) then
		return {1, count, mean, math.sqrt(variance), samples, threshold, deviation}
	end
end
return {0, count, mean, math.sqrt(variance), samples, threshold, deviation}
`)

type anomalyAnalysis struct {
	Flagged         bool
	ObservedCount   float64
	BaselineMean    float64
	BaselineStdDev  float64
	BaselineSamples float64
	Threshold       float64
	DeviationScore  float64
}

func main() {
	redisURL := os.Getenv("REDIS_URL")
	if redisURL != "" {
		opt, err := redis.ParseURL(redisURL)
		if err != nil {
			log.Fatalf("Failed to parse Redis URL: %v", err)
		}
		rdb = redis.NewClient(opt)
	} else {
		rdb = redis.NewClient(&redis.Options{Addr: envOrDefault("REDIS_ADDR", "localhost:6379")})
	}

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
	dbConn, err := net.Dial("tcp", envOrDefault("POSTGRES_ADDR", "localhost:5433"))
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

		if rawSQL, ok := queryFromWireMessage(buffer[:n]); ok {
			go detectNPlusOne(rawSQL)
		}

		dbConn.Write(buffer[:n]) // Forward Client request to DB
	}
}

func queryFromWireMessage(message []byte) (string, bool) {
	if len(message) < 6 {
		return "", false
	}

	switch message[0] {
	case 'Q':
		return string(bytes.Trim(message[5:], "\x00")), true
	case 'P':
		payload := message[5:]
		statementEnd := bytes.IndexByte(payload, 0)
		if statementEnd < 0 || statementEnd+1 >= len(payload) {
			return "", false
		}
		queryEnd := bytes.IndexByte(payload[statementEnd+1:], 0)
		if queryEnd < 0 {
			return "", false
		}
		return string(payload[statementEnd+1 : statementEnd+1+queryEnd]), true
	default:
		return "", false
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

	analysis := adaptiveAnalysis(normalizedSQL, time.Now())
	if analysis.Flagged {
		log.Printf("N+1 CASCADE DETECTED: %s", normalizedSQL)
		sendTelemetry(normalizedSQL, analysis)
	}
}

func adaptiveAnomaly(normalizedSQL string, now time.Time) bool {
	return adaptiveAnalysis(normalizedSQL, now).Flagged
}

func adaptiveAnalysis(normalizedSQL string, now time.Time) anomalyAnalysis {
	analysis := anomalyAnalysis{}
	if rdb == nil || normalizedSQL == "" {
		return analysis
	}

	result, err := adaptiveDetectorScript.Run(
		context.Background(),
		rdb,
		[]string{
			normalizedSQL,
			normalizedSQL + ":adaptive-bucket",
			normalizedSQL + ":adaptive-baseline",
			normalizedSQL + ":adaptive-alert",
		},
		now.UnixNano()/int64(time.Second),
		int64(adaptiveWindow/time.Second),
	).Result()
	if err != nil {
		return analysis
	}
	values, ok := result.([]interface{})
	if !ok || len(values) != 7 {
		return analysis
	}
	analysis.Flagged = redisNumber(values[0]) == 1
	analysis.ObservedCount = redisNumber(values[1])
	analysis.BaselineMean = redisNumber(values[2])
	analysis.BaselineStdDev = redisNumber(values[3])
	analysis.BaselineSamples = redisNumber(values[4])
	analysis.Threshold = redisNumber(values[5])
	analysis.DeviationScore = redisNumber(values[6])
	return analysis
}

func redisNumber(value interface{}) float64 {
	switch number := value.(type) {
	case int64:
		return float64(number)
	case string:
		parsed, _ := strconv.ParseFloat(number, 64)
		return parsed
	default:
		return 0
	}
}

func sendTelemetry(sql string, analysis anomalyAnalysis) {
	payload := map[string]interface{}{
		"query_structure":  sql,
		"timestamp":        time.Now(),
		"reason":           fmt.Sprintf("Observed %.2f queries/window exceeded the adaptive threshold of %.2f; baseline was %.2f queries/window across %.0f completed windows.", analysis.ObservedCount, analysis.Threshold, analysis.BaselineMean, analysis.BaselineSamples),
		"observed_count":   analysis.ObservedCount,
		"baseline_mean":    analysis.BaselineMean,
		"baseline_stddev":  analysis.BaselineStdDev,
		"baseline_samples": analysis.BaselineSamples,
		"threshold":        analysis.Threshold,
		"deviation_score":  analysis.DeviationScore,
	}
	jsonData, _ := json.Marshal(payload)
	// Send to Node.js API (fails silently if Node isn't running yet)
	http.Post(envOrDefault("TELEMETRY_URL", "http://localhost:5000")+"/api/alerts", "application/json", bytes.NewBuffer(jsonData))
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
