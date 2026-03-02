# Incident Triage

A Go service that streams incident tickets, uses a [Google ADK](https://google.github.io/adk-docs/get-started/go/)-powered Gemini agent to classify each ticket's `short_description` as a CPU, memory, or storage threshold alert, generates a remediation recommendation, and persists the result to PostgreSQL.

For full design details see [docs/design.md](docs/design.md).

## Overview

For each incoming ticket the service:

1. **Streams** the `short_description` from an incident source (HTTP NDJSON stream or CSV file)
2. **Classifies** the description using a Gemini agent (`gemini-2.5-flash`) via the Google ADK for Go — returns `cpu`, `memory`, `storage`, or empty (discarded)
3. **Recommends** — a second Gemini agent generates a concise, actionable remediation for matched tickets
4. **Persists** the classification and recommendation to PostgreSQL

## Architecture

```
Incident Source  ──►  Stream Consumer  ──►  Classifier Agent  ──►  Recommender Agent  ──►  PostgreSQL
(HTTP / CSV)          internal/stream        (Google ADK +          (Google ADK +           internal/store
                                              Gemini 2.5 Flash)      Gemini 2.5 Flash)
```

Non-threshold tickets (e.g. HTTP errors, SSL expiry, DNS failures) are discarded after classification and never reach the recommender or database.

## Alert Classifications

| Category | Example `short_description` |
|----------|-----------------------------|
| **cpu**     | `High CPU utilization on web-prod-05 sustained at 95%` |
| **memory**  | `Memory usage critical on db-prod-03 - 94% utilized (30.2GB of 32GB)` |
| **storage** | `SAN volume VOL_PROD_DATA_01 at 88% capacity - 440GB of 500GB used` |
| *(discarded)* | `Web application returning HTTP 502 Bad Gateway errors` |

## Prerequisites

- Go 1.24.4+
- PostgreSQL
    - docker run --name incident_triage -e POSTGRES_PASSWORD=your_db_password -p 5432:5432 -d postgres:16-alpine
- Google AI Studio API key (`GOOGLE_API_KEY`) **or** GCP project with Vertex AI enabled

## Getting Started

### 1. Clone and install dependencies

```bash
git clone https://github.com/<your-org>/incident_triage.git
cd incident_triage
go mod tidy
```

### 2. Configure environment variables

```bash
cp .env.example .env
```

```env
# GenAI — Google AI Studio (dev) or leave unset to use Vertex AI ADC (prod)
GOOGLE_API_KEY=your_api_key_here

# Database
DB_HOST=localhost
DB_PORT=5432
DB_NAME=incident_triage
DB_USER=postgres
DB_PASSWORD=your_db_password

# Incident source: "http" (production) or "csv" (test harness)
STREAM_SOURCE=http
INCIDENT_STREAM_URL=https://your-incident-source/api/stream
INCIDENT_STREAM_TOKEN=your_token_here

# Optional tuning
GEMINI_MODEL=gemini-2.5-flash
WORKER_COUNT=5
```

### 3. Run database migrations

```bash
go run ./cmd/migrate
```

### 4. Start the service

```bash
go run ./cmd/server
```

## Test Harness

A CSV file of 50 mock incident tickets is provided for local development and validation without a live incident stream.

**Run the pipeline against mock data and print a validation report (no database required):**

```bash
go run ./cmd/harness --csv ./testharness/mock_incidents.csv
```

**Run the full pipeline with the mock CSV persisting to a test database:**

```bash
STREAM_SOURCE=csv CSV_PATH=./testharness/mock_incidents.csv go run ./cmd/server
```

Expected harness results:

| Metric | Expected |
|--------|----------|
| Total tickets | 50 |
| CPU alerts | 14 |
| Memory alerts | 14 |
| Storage alerts | 13 |
| Non-threshold (discarded) | 9 |

See [docs/design.md § 6](docs/design.md) for full test harness details including how to add new test cases.

## Project Structure

```
incident_triage/
├── cmd/
│   ├── server/        # Pipeline orchestrator — wires all components
│   ├── migrate/       # Standalone database migration runner
│   └── harness/       # Test harness CLI (CSV in, validation report out)
├── internal/
│   ├── stream/        # Reader interface; CSV and HTTP implementations
│   ├── classifier/    # ADK llmagent — classifies short_description
│   ├── recommender/   # ADK llmagent — generates remediation text
│   └── store/         # PostgreSQL persistence (Store interface + impl)
├── migrations/        # Ordered SQL migration files
├── testharness/
│   └── mock_incidents.csv   # 50 rows of mock incident data
└── docs/
    └── design.md      # Full system design and ADK integration details
```

## GenAI Integration

Both the classifier and recommender are built as independent `llmagent` instances using the [Google Agent Development Kit for Go](https://github.com/google/adk-go) (`google.golang.org/adk`). Each agent uses structured JSON output (`OutputSchema`) to guarantee machine-parseable responses. For local development, authentication uses a Google AI Studio API key. For production, Application Default Credentials (ADC) authenticate against Vertex AI with no API key required.

See [docs/design.md § 3.2 and § 3.3](docs/design.md) for agent instructions, ADK wiring code, and session strategy.

## Database Schema

```sql
CREATE TABLE recommendations (
    id                SERIAL PRIMARY KEY,
    ticket_id         TEXT        NOT NULL UNIQUE,
    short_description TEXT        NOT NULL,
    alert_type        TEXT        NOT NULL CHECK (alert_type IN ('cpu', 'memory', 'storage')),
    recommendation    TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

## Contributing

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/my-change`)
3. Commit your changes
4. Open a pull request

## License

[MIT](LICENSE)
