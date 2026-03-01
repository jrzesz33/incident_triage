# Incident Triage — System Design

## 1. Overview

Incident Triage is a Go service that ingests a continuous stream of IT incident tickets, uses a Google ADK-powered Gemini agent to classify each ticket's `short_description` as a **CPU**, **memory**, or **storage** threshold alert, generates a remediation recommendation for matched tickets, and persists the result to a PostgreSQL database.

---

## 2. High-Level Architecture

```
┌──────────────────────────────────────────────────────────────────┐
│                        cmd/server                                │
│                    (pipeline orchestrator)                       │
└──────┬───────────────────────────────────────────────────────────┘
       │
       ▼
┌─────────────┐     Ticket      ┌───────────────────┐   ClassifiedTicket
│  internal/  │ ──────────────► │    internal/       │ ──────────────────►
│   stream    │                 │    classifier      │
│             │                 │  (Google ADK +     │
│ CSV / HTTP  │                 │   Gemini agent)    │
│  consumer   │                 └───────────────────┘
└─────────────┘                          │
                                         │ alert_type = cpu|memory|storage
                                         ▼
                               ┌───────────────────┐   Recommendation
                               │   internal/        │ ──────────────────►
                               │   recommender      │
                               │  (Google ADK +     │
                               │   Gemini agent)    │
                               └───────────────────┘
                                         │
                                         ▼
                               ┌───────────────────┐
                               │   internal/store   │
                               │   (PostgreSQL)     │
                               └───────────────────┘
```

Tickets that do not match a threshold alert category are discarded after classification. Only `cpu`, `memory`, and `storage` results flow to the recommender and store.

---

## 3. Component Design

### 3.1 `internal/stream` — Incident Stream Consumer

**Responsibility:** Produce a channel of `Ticket` structs from an incident source.

**Sources supported:**
- **CSV file** — reads `testharness/mock_incidents.csv` for local development and testing
- **HTTP stream** — consumes a newline-delimited JSON (NDJSON) endpoint for production

**Key types:**

```go
type Ticket struct {
    Number           string    // e.g. "INC10001"
    ShortDescription string    // raw alert text
    OpenedAt         time.Time
    AssignmentGroup  string
    Source           string    // e.g. "Netcool"
}

type Reader interface {
    Read(ctx context.Context) (<-chan Ticket, <-chan error)
}
```

**Implementations:**

| Struct | Source |
|--------|--------|
| `CSVReader` | Local CSV file (testharness) |
| `HTTPStreamReader` | NDJSON HTTP endpoint (production) |

Both implement `Reader` so the pipeline is source-agnostic.

---

### 3.2 `internal/classifier` — Google ADK Classification Agent

**Responsibility:** Determine whether a `short_description` represents a CPU, memory, or storage threshold alert.

**Framework:** [Google Agent Development Kit for Go](https://github.com/google/adk-go) (`google.golang.org/adk`)

**Model:** `gemini-2.5-flash` (via Google AI Studio API key or Vertex AI)

#### Agent Configuration

```go
// Instruction given to the Gemini agent
const classifierInstruction = `
You are an IT incident classifier. Given the short_description of an incident ticket,
determine whether it represents a threshold alert for one of the following categories:

- cpu: CPU utilization, processor load, CPU ready time, iowait, run queue
- memory: RAM, heap, JVM memory, swap, paging, OOM, non-paged pool, huge pages
- storage: disk usage, filesystem capacity, SAN/LUN/volume utilization, datastore

If the description matches one of these categories, respond with ONLY a JSON object:
{"alert_type": "<cpu|memory|storage>"}

If it does not match any threshold alert category, respond with ONLY:
{"alert_type": ""}

Do not include any explanation. Respond with JSON only.
`
```

#### ADK Wiring

```go
model, _ := gemini.NewModel(ctx, "gemini-2.5-flash", &genai.ClientConfig{
    APIKey: os.Getenv("GOOGLE_API_KEY"),
})

agent, _ := llmagent.New(llmagent.Config{
    Name:        "incident_classifier",
    Model:       model,
    Instruction: classifierInstruction,
    OutputSchema: &genai.Schema{
        Type: genai.TypeObject,
        Properties: map[string]*genai.Schema{
            "alert_type": {Type: genai.TypeString},
        },
    },
})

runner, _ := runner.New(runner.Config{
    AppName:        "incident_triage",
    Agent:          agent,
    SessionService: session.InMemoryService(),
})
```

#### Classification Flow

```
Ticket.ShortDescription
        │
        ▼
  ADK Runner.Run()
  (genai.Content{Role:"user", Parts:[{Text: shortDescription}]})
        │
        ▼
  Gemini agent processes with classifierInstruction
        │
        ▼
  event.IsFinalResponse() → parse JSON → alert_type
        │
        ▼
  ClassifiedTicket{Ticket, AlertType}  // AlertType="" → discard
```

**Key type:**

```go
type ClassifiedTicket struct {
    Ticket
    AlertType string // "cpu" | "memory" | "storage" | "" (discard)
}
```

---

### 3.3 `internal/recommender` — Google ADK Recommendation Agent

**Responsibility:** Generate a concise, actionable remediation recommendation given the ticket description and its alert type.

**Framework:** Google ADK for Go — separate `llmagent` instance from the classifier.

**Model:** `gemini-2.5-flash`

#### Agent Configuration

```go
const recommenderInstruction = `
You are an experienced IT operations engineer. You will be given an incident ticket
short_description and its alert category (cpu, memory, or storage).

Provide a concise, actionable remediation recommendation of 2-4 sentences. Focus on:
- Immediate triage steps an on-call engineer should take
- Common root causes to investigate
- Preventive measures to avoid recurrence

Respond with ONLY a JSON object:
{"recommendation": "<your recommendation text>"}
`
```

#### Input to the Agent

The recommender receives a structured prompt combining alert type and original description:

```
Alert Type: memory
Description: Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)
```

#### Output type:

```go
type Recommendation struct {
    TicketID         string
    ShortDescription string
    AlertType        string
    Recommendation   string
    CreatedAt        time.Time
}
```

---

### 3.4 `internal/store` — Database Persistence

**Responsibility:** Write `Recommendation` records to PostgreSQL.

**Interface:**

```go
type Store interface {
    Save(ctx context.Context, r Recommendation) error
    GetByTicketID(ctx context.Context, ticketID string) (*Recommendation, error)
    List(ctx context.Context, limit, offset int) ([]Recommendation, error)
}
```

**Schema:**

```sql
CREATE TABLE recommendations (
    id                SERIAL PRIMARY KEY,
    ticket_id         TEXT        NOT NULL UNIQUE,
    short_description TEXT        NOT NULL,
    alert_type        TEXT        NOT NULL CHECK (alert_type IN ('cpu', 'memory', 'storage')),
    recommendation    TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_recommendations_alert_type ON recommendations (alert_type);
CREATE INDEX idx_recommendations_created_at ON recommendations (created_at DESC);
```

**Driver:** `database/sql` with `github.com/lib/pq` (PostgreSQL driver)

---

### 3.5 `cmd/server` — Pipeline Orchestrator

**Responsibility:** Initialize all components, wire the pipeline, and run the service loop.

**Startup sequence:**

```
1. Load config from environment variables
2. Connect to PostgreSQL, verify connectivity
3. Run pending migrations (cmd/migrate logic embedded or called separately)
4. Initialize Google ADK model (gemini.NewModel)
5. Create classifier agent + runner (internal/classifier)
6. Create recommender agent + runner (internal/recommender)
7. Create stream reader (CSVReader or HTTPStreamReader based on config)
8. Start pipeline loop:
   for ticket := range stream.Read():
       classified := classifier.Classify(ticket)
       if classified.AlertType == "":
           continue
       rec := recommender.Recommend(classified)
       store.Save(rec)
```

**Concurrency model:**

The pipeline processes tickets concurrently using a worker pool. A configurable `WORKER_COUNT` (default: 5) controls how many tickets are classified and recommended in parallel. Each worker owns its own ADK session ID to maintain session isolation.

```
stream.Read() ──► [ticket channel] ──► worker 1 ──► classifier ──► recommender ──► store
                                   ──► worker 2 ──► classifier ──► recommender ──► store
                                   ──► worker 3 ──► ...
```

---

### 3.6 `cmd/migrate` — Database Migrations

Applies SQL migration files from `migrations/` in order. Uses a `schema_migrations` table to track applied versions. Can be run standalone or embedded in `cmd/server` startup.

---

## 4. Google ADK Integration Details

### 4.1 Dependencies

```bash
go get google.golang.org/adk
go get google.golang.org/genai
go get github.com/lib/pq
```

**Module:** `google.golang.org/adk` (requires Go 1.24.4+)

### 4.2 Session Strategy

Each worker uses a dedicated, persistent session ID (`worker-{n}`) created once at startup. The classifier and recommender agents each use `session.InMemoryService()` since classification is stateless — no conversation history is needed between tickets.

### 4.3 Authentication

| Environment | Auth Method |
|-------------|-------------|
| Local / dev | `GOOGLE_API_KEY` via Google AI Studio |
| Production  | Application Default Credentials (Vertex AI) — no API key, `genai.ClientConfig{}` with no `APIKey` field |

### 4.4 Error Handling

- **Model errors:** Log and skip the ticket; do not write a partial record to the database.
- **Unparseable JSON response:** Retry once with an explicit re-prompt; if still invalid, skip and log.
- **Database errors:** Log and push the `Recommendation` to a dead-letter buffer (in-memory queue) for retry.

---

## 5. Configuration

All configuration is provided via environment variables:

| Variable | Required | Description |
|----------|----------|-------------|
| `GOOGLE_API_KEY` | Dev only | Google AI Studio API key |
| `GOOGLE_CLOUD_PROJECT` | Prod only | GCP project ID (Vertex AI) |
| `GOOGLE_CLOUD_LOCATION` | Prod only | Vertex AI region (e.g. `us-central1`) |
| `GEMINI_MODEL` | No | Model name (default: `gemini-2.5-flash`) |
| `DB_HOST` | Yes | PostgreSQL host |
| `DB_PORT` | No | PostgreSQL port (default: `5432`) |
| `DB_NAME` | Yes | Database name |
| `DB_USER` | Yes | Database user |
| `DB_PASSWORD` | Yes | Database password |
| `INCIDENT_STREAM_URL` | Prod only | NDJSON stream endpoint |
| `INCIDENT_STREAM_TOKEN` | Prod only | Bearer token for stream auth |
| `STREAM_SOURCE` | No | `csv` or `http` (default: `http`) |
| `CSV_PATH` | No | Path to CSV file when `STREAM_SOURCE=csv` |
| `WORKER_COUNT` | No | Pipeline concurrency (default: `5`) |

---

## 6. Test Harness

### 6.1 Purpose

The test harness enables end-to-end validation of the full pipeline — from ticket ingestion through classification, recommendation, and database persistence — without requiring a live incident stream.

### 6.2 Mock Data

`testharness/mock_incidents.csv` contains **50 rows** of realistic incident data:

| Category | Count | Example `short_description` |
|----------|-------|-----------------------------|
| CPU threshold | 14 | `CPU utilization on app-prod-01 at 90%` |
| Memory threshold | 14 | `Memory usage critical on db-prod-03 - 94% utilized` |
| Storage threshold | 13 | `SAN volume VOL_PROD_DATA_01 at 88% capacity` |
| Non-threshold (negative cases) | 9 | `Web application returning HTTP 502 errors` |

The 9 non-threshold incidents are intentional — they validate that the classifier correctly rejects unrelated tickets.

### 6.3 Running the Test Harness

Set `STREAM_SOURCE=csv` and `CSV_PATH` to point at the mock file, then run the server normally:

```bash
export STREAM_SOURCE=csv
export CSV_PATH=./testharness/mock_incidents.csv
export GOOGLE_API_KEY=your_key_here
export DB_HOST=localhost
export DB_NAME=incident_triage_test
export DB_USER=postgres
export DB_PASSWORD=yourpassword

go run ./cmd/server
```

Alternatively, run the dedicated harness command (no database required — results print to stdout):

```bash
go run ./cmd/harness --csv ./testharness/mock_incidents.csv
```

The harness command outputs a validation report:

```
Incident Triage — Test Harness Report
======================================
Total tickets processed : 50
  Classified as CPU     : 14
  Classified as memory  : 14
  Classified as storage : 13
  Not matched (skipped) : 9
  Errors                : 0

[INC10001] cpu
  Description : CPU utilization on app-prod-01 has exceeded 90% threshold for 15 minutes
  Rec'n       : Check top/htop for runaway processes. Review recent deployments that
                may have introduced a CPU-intensive workload. Consider scaling
                horizontally or setting CPU limits on the offending process.

[INC10002] memory
  ...
```

### 6.4 Validation Criteria

A successful harness run meets all of the following:

| Check | Expected |
|-------|----------|
| Total processed | 50 |
| CPU classifications | 14 |
| Memory classifications | 14 |
| Storage classifications | 13 |
| Non-threshold rejections | 9 |
| Errors | 0 |
| Recommendations non-empty | All 41 matched tickets |

### 6.5 Adding New Test Cases

Add rows to `testharness/mock_incidents.csv` following the existing format. Use `INC10051`, `INC10052`, etc. for number continuity. Update the expected counts in the validation report accordingly.

---

## 7. Directory Structure

```
incident_triage/
├── cmd/
│   ├── server/
│   │   └── main.go          # Pipeline orchestrator entry point
│   ├── migrate/
│   │   └── main.go          # Standalone migration runner
│   └── harness/
│       └── main.go          # Test harness CLI (CSV → stdout report)
├── internal/
│   ├── stream/
│   │   ├── reader.go        # Reader interface + Ticket type
│   │   ├── csv.go           # CSVReader implementation
│   │   └── http.go          # HTTPStreamReader implementation
│   ├── classifier/
│   │   ├── classifier.go    # Classifier interface + ClassifiedTicket type
│   │   └── adk.go           # Google ADK llmagent implementation
│   ├── recommender/
│   │   ├── recommender.go   # Recommender interface + Recommendation type
│   │   └── adk.go           # Google ADK llmagent implementation
│   └── store/
│       ├── store.go         # Store interface
│       └── postgres.go      # PostgreSQL implementation
├── migrations/
│   ├── 001_create_recommendations.sql
│   └── 002_add_indexes.sql
├── testharness/
│   └── mock_incidents.csv   # 50 rows of mock incident data
├── docs/
│   └── design.md            # This document
├── .devcontainer/
│   └── devcontainer.json
├── .github/
│   └── dependabot.yml
├── CLAUDE.md
└── README.md
```

---

## 8. Data Flow — End-to-End Example

**Input ticket (from CSV or stream):**
```
INC10002, "Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)",
2026-02-01 04:37:21, Database Administration, Netcool
```

**Step 1 — Classifier agent prompt:**
```
Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)
```

**Step 1 — Classifier agent response:**
```json
{"alert_type": "memory"}
```

**Step 2 — Recommender agent prompt:**
```
Alert Type: memory
Description: Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)
```

**Step 2 — Recommender agent response:**
```json
{
  "recommendation": "Immediately identify the top memory-consuming processes on db-prod-03
  using 'ps aux --sort=-%mem' or equivalent. Check for memory leaks in the database
  process, particularly large sort operations or uncached query plans. Consider restarting
  non-critical services to free memory short-term and plan a RAM upgrade or query
  optimization review to prevent recurrence."
}
```

**Step 3 — Database record written:**
```
ticket_id         : INC10002
short_description : Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)
alert_type        : memory
recommendation    : Immediately identify the top memory-consuming processes...
created_at        : 2026-02-01 04:37:31Z
```
