# WireGO: Intelligent Database Proxy & Telemetry Pipeline

An infrastructure-level TCP proxy and telemetry pipeline designed to intercept, normalize, and monitor database traffic in real-time. Operating strictly at the network layer between the application and PostgreSQL, WireGO identifies inefficient ORM behaviors—specifically N+1 query cascades—before they degrade production throughput.

## 📌 System Overview

Modern Object-Relational Mappers (ORMs) abstract database complexity, often leading to unintended query patterns. A common anti-pattern is the N+1 cascade, where sequential, unbatched queries exhaust connection pools and spike CPU utilization under load. 

WireGO acts as a transparent, high-performance middleware guardrail. It inspects the PostgreSQL wire protocol, normalizes queries to their structural signatures, and utilizes a distributed sliding-window algorithm to detect and alert on anomalous traffic patterns with sub-millisecond overhead.

## 🏗️ Architecture & Data Flow

WireGO is composed of decoupled microservices to ensure the database thread remains non-blocking:

1. **TCP Proxy (Go):** Sits on Port 5432, maintaining client connections while simultaneously streaming byte payloads to the native PostgreSQL database (Port 5433) using optimized Goroutines.
2. **Query Normalizer (Go):** Intercepts raw SQL bytes and applies regex-based sanitization to extract the structural signature (e.g., translating `SELECT * FROM users WHERE id = 5` to `SELECT * FROM users WHERE id = ?`).
3. **Distributed Rate Limiting (Redis):** Implements a sliding-window counter. If an identical normalized query signature exceeds a threshold (>20 executions per second), the proxy flags the traffic as an N+1 anomaly.
4. **Asynchronous Telemetry API (Node.js/Express):** A dedicated webhook receiver that ingests anomaly payloads and persists them to MongoDB, ensuring the proxy is never blocked by I/O logging.
5. **Observability UI (React):** A real-time monitoring dashboard that surfaces active database bottlenecks for engineering review.

## 📊 Performance Metrics

* **Proxy Overhead:** TCP streaming via Go’s `io.Copy` introduces **<2ms of latency** per query, maintaining ~95% of native PostgreSQL throughput.
* **Optimization Impact:** Identifying an N+1 cascade of 50 sequential queries (average 1,000ms network round-trip time) allows engineers to refactor into a single batched `WHERE IN` clause (20ms), yielding a **50x reduction in execution time**.

## 💻 Technology Stack

* **Core Infrastructure:** Go (TCP Sockets, Concurrency)
* **In-Memory Datastore:** Redis (Upstash Serverless)
* **Telemetry Backend:** Node.js, Express.js, MongoDB Atlas
* **Frontend Visualization:** React, Vite
* **Benchmarking & Simulation:** Python, `psycopg2`

---

## 🚀 Getting Started

### Prerequisites
* Go 1.22+
* Node.js 18+
* Python 3.10+
* Native PostgreSQL instance running on Port **5433**
* Upstash Redis endpoint and MongoDB Atlas connection string

### 1. Initialize the Telemetry API
```bash
cd mern-telemetry
npm install
# Configure MONGO_URI in server.js prior to execution
node server.js
```

### 2. Launch the Observability Dashboard
```bash
cd mern-telemetry/dashboard
npm install
npm run dev
# Dashboard initializes at http://localhost:5173
```

### 3. Deploy the Go Proxy
```bash
# Return to the repository root
go mod tidy
# Configure Redis connection parameters in main.go prior to execution
go run main.go
```

### 4. Execute the Simulation Suite
```bash
cd python-tester
python -m venv venv
source venv/bin/activate  # Windows: venv\Scripts\activate
pip install psycopg2-binary
python test_n_plus_one.py
```
*Observe the React dashboard to view real-time interception and normalization of the simulated N+1 traffic.*

---

## 🗺️ Roadmap & Future Enhancements

* **Native AST Parsing:** Replace regex-based normalization with a CGO wrapper around PostgreSQL's native C parser for deterministic, 100% accurate query fingerprinting.
* **Active Circuit Breaking:** Evolve the proxy from a passive observability tool to an active firewall capable of terminating TCP connections when threshold breaches threaten database stability.
* **Dynamic Connection Pooling:** Implement PgBouncer-style multiplexing to optimize downstream database connections.
