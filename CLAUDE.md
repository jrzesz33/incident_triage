# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Purpose

Stream incident tickets, classify each ticket's `short_description` field using a Google ADK-powered Gemini agent as a **CPU**, **memory**, or **storage** threshold alert (or none of the above), generate a remediation recommendation for matched tickets, and persist the result to PostgreSQL.

Full design: [`docs/design.md`](docs/design.md)

## Runtime & Toolchain

- **Language:** Go 1.24.4+ required (Google ADK minimum); devcontainer ships Go 1.25
- **GenAI framework:** Google Agent Development Kit for Go — `google.golang.org/adk`
- **Gemini model:** `gemini-2.5-flash` (configurable via `GEMINI_MODEL`)
- **Database:** PostgreSQL via `github.com/lib/pq`
- **Dev container extras:** GitHub CLI, Node.js, Claude Code

## Common Commands

```bash
# Build
go build ./...

# Run all tests
go test ./...

# Run a single test
go test ./internal/classifier -run TestClassify

# Run with race detector
go test -race ./...

# Lint / vet
go vet ./...

# Tidy dependencies
go mod tidy

# Run the service (production stream)
go run ./cmd/server

# Run database migrations
go run ./cmd/migrate

# Run test harness (CSV → stdout validation report, no DB needed)
go run ./cmd/harness --csv ./testharness/mock_incidents.csv

# Run service against mock CSV with a test database
STREAM_SOURCE=csv CSV_PATH=./testharness/mock_incidents.csv go run ./cmd/server
```

## Architecture

Three-stage pipeline wired in `cmd/server`:

```
internal/stream → internal/classifier (ADK) → internal/recommender (ADK) → internal/store
```

| Package | Responsibility |
|---------|---------------|
| `internal/stream` | `Reader` interface; `CSVReader` (testharness) and `HTTPStreamReader` (production) emit `Ticket` structs |
| `internal/classifier` | ADK `llmagent` — sends `short_description` to Gemini; returns `cpu`, `memory`, `storage`, or `""` via structured JSON output |
| `internal/recommender` | ADK `llmagent` — generates 2-4 sentence remediation for matched tickets via structured JSON output |
| `internal/store` | `Store` interface + PostgreSQL implementation |
| `cmd/server` | Wires pipeline; runs worker pool (`WORKER_COUNT`, default 5) |
| `cmd/migrate` | Applies SQL files from `migrations/` in order |
| `cmd/harness` | Feeds `testharness/mock_incidents.csv` through classifier + recommender; prints validation report |

Only tickets classified as `cpu`, `memory`, or `storage` reach the recommender and store. Empty `AlertType` tickets are silently discarded.

## Google ADK Pattern

Both classifier and recommender follow the same wiring pattern. Each is a stateless `llmagent` with `session.InMemoryService()` and structured `OutputSchema` for reliable JSON extraction:

```go
model, _ := gemini.NewModel(ctx, os.Getenv("GEMINI_MODEL"), &genai.ClientConfig{
    APIKey: os.Getenv("GOOGLE_API_KEY"), // omit for Vertex AI ADC in prod
})
agent, _ := llmagent.New(llmagent.Config{
    Name:         "incident_classifier",
    Model:        model,
    Instruction:  classifierInstruction,
    OutputSchema: &genai.Schema{...},
})
r, _ := runner.New(runner.Config{
    AppName:        "incident_triage",
    Agent:          agent,
    SessionService: session.InMemoryService(),
})
// Invoke:
for event, err := range r.Run(ctx, userID, sessionID, msg, agent.RunConfig{}) {
    if event.IsFinalResponse() { /* parse event.Content */ }
}
```

Each pipeline worker gets its own session ID (`worker-{n}`) to avoid cross-contamination.

## Key Types

```go
type Ticket struct {
    Number           string
    ShortDescription string
    OpenedAt         time.Time
    AssignmentGroup  string
    Source           string
}

type ClassifiedTicket struct {
    Ticket
    AlertType string // "cpu" | "memory" | "storage" | ""
}

type Recommendation struct {
    TicketID         string
    ShortDescription string
    AlertType        string
    Recommendation   string
    CreatedAt        time.Time
}
```

## Environment Variables

| Variable | Required | Notes |
|----------|----------|-------|
| `GOOGLE_API_KEY` | Dev | Google AI Studio key; omit for Vertex AI ADC |
| `GOOGLE_CLOUD_PROJECT` | Prod | GCP project for Vertex AI |
| `GOOGLE_CLOUD_LOCATION` | Prod | Vertex AI region (e.g. `us-central1`) |
| `GEMINI_MODEL` | No | Default: `gemini-2.5-flash` |
| `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD` | Yes | PostgreSQL connection |
| `STREAM_SOURCE` | No | `http` (default) or `csv` |
| `CSV_PATH` | When `csv` | Path to CSV file |
| `INCIDENT_STREAM_URL` | Prod | NDJSON stream endpoint |
| `INCIDENT_STREAM_TOKEN` | Prod | Bearer token for stream auth |
| `WORKER_COUNT` | No | Pipeline concurrency, default `5` |

## Test Harness

`testharness/mock_incidents.csv` — 50 rows: 14 CPU, 14 memory, 13 storage, 9 non-threshold negative cases.

Expected `cmd/harness` output: 41 recommendations generated, 9 discarded, 0 errors.
