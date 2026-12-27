# Ledger Worker

> Event-driven Go worker for asynchronous ledger processing, integrating Amazon SQS, backend services, distributed tracing and resilient HTTP communication.

## Overview

Ledger Worker is a Go-based backend service responsible for asynchronously processing ledger-related events received through Amazon SQS.

The worker consumes messages from the SQS queue `balance-sqs-queue` (subscribed to `balances-sns-topic` with a `process_entry` filter), validates and transforms the incoming SNS notification into a domain representation, and forwards it to the Ledger Events API with producer `balances`.

The project was created to explore practical patterns commonly used in distributed backend systems, including:

- Event-driven architecture
- Asynchronous message processing
- Microservices integration
- Domain-oriented application structure
- Circuit breaker
- Distributed tracing
- Structured logging
- Graceful shutdown
- Infrastructure as Code
- Kubernetes deployment
- Local AWS-compatible development with LocalStack

## Architecture

The worker follows a layered structure separating domain logic from infrastructure concerns.

```text
                         ┌──────────────────────┐
                         │     Balances API     │
                         └──────────┬───────────┘
                                    │
                                    │ Events
                                    ▼
                         ┌──────────────────────┐
                         │   balances-sns-topic │
                         └──────────┬───────────┘
                                    │
                        Filtered subscription (process_entry)
                                    │
                                    ▼
                         ┌──────────────────────┐
                         │      Amazon SQS      │
                         │   balance-sqs-queue  │
                         └──────────┬───────────┘
                                    │
                              Message Consumer
                                    │
                                    ▼
                         ┌──────────────────────┐
                         │    Ledger Worker     │
                         │                      │
                         │       Go Service     │
                         └──────────┬───────────┘
                                    │
                          Deserialize / Transform
                                    │
                                    ▼
                         ┌──────────────────────┐
                         │    Domain Service    │
                         │                      │
                         │   Ledger Event       │
                         └──────────┬───────────┘
                                    │
                             HTTP + Circuit Breaker
                                    │
                                    ▼
                         ┌──────────────────────┐
                         │    Ledger Events     │
                         │         API          │
                         └──────────────────────┘
```

The worker also integrates with OpenTelemetry for distributed observability.

## Event Processing Flow

The main processing pipeline is:

```text
SNS Notification Envelope (SQS Message)
    │
    ▼
Message Handler
    │
    ▼
Unwrap SNS Envelope / Deserialize Event
    │
    ▼
Build Domain Event
    │
    ├── Correlation ID
    ├── Organization ID
    ├── Program ID
    ├── Account ID
    ├── Processing Code
    ├── Amounts
    └── Fees
    │
    ▼
Ledger Domain Service
    │
    ▼
Ledger Events API
    │
    ▼
HTTP Response
```

The consumer accepts only SQS messages carrying an SNS `Notification` envelope (`{"Type": "Notification", "Message": "..."}`). Only `process_entry` events are transformed into a domain-oriented `ledger.Event`; other event types are acknowledged and ignored. `account_id` is a canonical UUID string (`8-4-4-4-12`, case-insensitive on input, normalized to lowercase) and is sent to `POST /v1/ledger/events` as a string; invalid, nil, numeric, or missing values are treated as invalid messages without calling `ledger-events`. The local example event uses `00000000-0000-4000-8000-000000000001`; the service version remains `v1.1.0`.

Amounts and fees are represented using decimal arithmetic to avoid relying on floating-point values for financial calculations.

## Domain Model

The domain layer contains the core representation of a ledger event:

```go
type Event struct {
    Cid            string
    OrgID          string
    ProgramID      int64
    AccountID      string
    ProcessingCode string
    Producer       string
    Amounts        map[string]decimal.Decimal
    Fees           map[string]decimal.Decimal
}
```

The domain is intentionally isolated from infrastructure implementations.

This allows the application logic to depend on abstractions rather than directly coupling business behavior to HTTP or messaging implementations.

## Project Structure

```text
ledger-worker/
├── cmd/
│   └── main.go
├── config/
│   └── config.go
├── internal/
│   ├── core/ledger/
│   │   ├── domain/                  # Event
│   │   ├── application/             # Service, tests, benchmarks
│   │   └── ports/                   # inbound.go, outbound.go, mock.go (gerado)
│   └── adapters/
│       ├── inbound/
│       │   ├── sqs/                 # consumer, DTOs, validação
│       │   └── http/
│       │       ├── server/          # Echo, health
│       │       └── shared/          # utilitários HTTP
│       └── outbound/
│           └── ledger-api/          # cliente HTTP, retry, circuit breaker
├── docs/
│   ├── model/
│   └── specs/
├── scripts/
│   ├── check-architecture.sh
│   ├── docker/
│   ├── k8s/
│   └── terraform/
├── docker-compose.yaml
├── Makefile
├── go.mod
└── go.sum
```

### `cmd/`

Composition root: builds config, `LedgerEventsApi`, the use case, the SQS client, the consumer and the HTTP server exactly once, then injects them. It starts OpenTelemetry, the health server and the SQS consumer; SIGINT/SIGTERM triggers graceful shutdown (`s.Shutdown`, `con.Close`, `otel.Shutdown`).

### `internal/core/ledger/`

Hexagonal core, free of transport dependencies:

- `domain/`: only the `Event` model.
- `application/`: `Service.CreateEvent` implements `ProcessEventUseCase`, adds tracing and delegates to `LedgerEventPublisher`.
- `ports/`: `ProcessEventUseCase` (inbound) and `LedgerEventPublisher`/`HealthChecker` (outbound). `mock.go` is generated with `go generate ./internal/core/ledger/...`.

### `internal/adapters/`

Infrastructure at the edges, always depending on the core:

- `inbound/sqs/`: SQS consumption, DTOs and message validation.
- `inbound/http/server/`: Echo server with liveness/readiness via the injected `HealthChecker`.
- `outbound/ledger-api/`: HTTP client with the unchanged retry policy and circuit breaker.

`make arch-check` enforces the dependency rule; see [`docs/specs/platform.md`](docs/specs/platform.md).

### `scripts/`

Contains infrastructure and local development resources:

- Docker configuration
- Kubernetes manifests
- Terraform configuration

### `docs/`

`docs/model/` contains the C4-style diagrams in Mermaid (`.mmd`). `docs/specs/` contains Spec Kit-style specifications reconstructed from the current implementation (in Portuguese), with a short index in [`docs/specs/README.md`](docs/specs/README.md).

## Resilience

One of the main goals of the project is to explore resilience patterns in distributed systems.

### Circuit Breaker

Communication with the Ledger Events API is protected by a circuit breaker using `sony/gobreaker`.

The circuit transitions after consecutive failures and temporarily prevents additional requests from reaching an unhealthy downstream service.

```text
                  ┌─────────────────┐
                  │  Ledger Worker  │
                  └────────┬────────┘
                           │
                           ▼
                   ┌───────────────┐
                   │ Circuit       │
                   │ Breaker       │
                   └───────┬───────┘
                           │
                    ┌──────┴──────┐
                    │             │
                 CLOSED          OPEN
                    │             │
                    ▼             ▼
              HTTP Request      Fail Fast
                    │
                    ▼
             Ledger Events API
```

The circuit breaker is created once at startup and shared by all messages. It trips after more than five consecutive failures and stays open for 15 seconds. Calls to the Ledger Events API retry up to three times on `429`, `5xx` or network errors (exponential backoff with jitter), and send `Idempotency-Key` with the correlation id so the API can deduplicate redeliveries.

## Asynchronous Processing

The worker consumes events asynchronously through Amazon SQS.

The SQS abstraction is provided by the `core-sdk` shared library.

This allows the worker to focus on domain processing while keeping messaging infrastructure encapsulated.

The architecture supports the separation:

```text
Messaging Infrastructure
          │
          ▼
    Message Handler
          │
          ▼
     Domain Service
          │
          ▼
 External Integration
```

This separation makes the application easier to evolve and test.

## Observability

The application integrates with OpenTelemetry for distributed tracing.

Tracing is propagated through the message processing flow and the downstream HTTP request.

Relevant contextual information such as correlation identifiers and tenant information is associated with the processing flow.

Structured logging is provided through the shared `core-sdk` library.

The local development environment includes:

- OpenTelemetry Collector
- Prometheus
- Zipkin

This allows the complete processing flow to be observed locally.

## Graceful Shutdown

The worker handles operating system termination signals and performs a graceful shutdown.

The shutdown flow includes:

1. Receive `SIGINT` or `SIGTERM`
2. Stop the HTTP server using a context with a fixed 25-second timeout
3. Shutdown OpenTelemetry
4. Complete service shutdown

The timeout is hardcoded in `cmd/main.go`, not configurable via environment variable.

## Infrastructure

The project includes infrastructure definitions for both local development and Kubernetes environments.

### LocalStack

LocalStack provides AWS-compatible local services for development and testing.

The Docker Compose environment enables:

- Amazon SQS
- Amazon SNS
- DynamoDB

The worker communicates with LocalStack through a configurable AWS endpoint.

### Terraform

The reference Terraform defines the SQS queues used by the application (`balance-sqs-queue`, `balance-sqs-dlq-queue`) and the `balances-sns-topic` subscription with an SNS envelope and a `process_entry` filter on the message body. In the lab, `infra-local` creates them through `make provision`; Docker mode uses LocalStack's `ready.d` init script. The Terraform provider still targets `192.168.67.2:30002` and is not part of the lab lifecycle.

### Kubernetes

The project includes Kubernetes manifests for:

- Deployment
- Service (`ClusterIP`, port `5002`; the worker consumes SQS and does not receive HTTP business traffic)
- ConfigMap `ledger-worker-env` with the non-secret environment

The worker deployment is configured with:

- Container resource requests and limits
- AWS configuration from an `aws-credentials` secret
- SQS queue configuration
- Ledger Events API endpoint
- OpenTelemetry endpoint
- Service name

The deployment pulls `clodoaldomarques/ledger-worker:latest` with `imagePullPolicy: Always`, so the `latest` image must be published (GitHub Actions publishes it on `main`) before applying the manifests.

## Local Development

### Requirements

- Go 1.26.1+ (the Docker build uses Go 1.27.1)
- Docker
- Docker Compose
- Kubernetes / Minikube (optional)
- AWS CLI (optional; `make send-event` falls back to `docker compose exec localstack awslocal`)
- Terraform (optional, only for the reference `make terraform` target)

### Configuration

`.env` is gitignored; copy `.env.example` to `.env`. `make run` loads it with `export $(cat .env | xargs)` and Docker Compose loads it via `env_file`. A local setup can start from:

```bash
APP_PORT=5002
AWS_ADDRESS="http://localhost:4566"
AWS_REGION="us-east-1"
AWS_ACCESS_KEY_ID="test"
AWS_SECRET_ACCESS_KEY="test"
BALANCE_QUEUE="http://localhost:4566/000000000000/balance-sqs-queue"
BALANCE_QUEUE_DLQ="http://localhost:4566/000000000000/balance-sqs-dlq-queue"
LEDGER_EVENTS_API_URL="http://localhost:1080"
OTEL_EXPORTER_OTLP_ENDPOINT="localhost:4317"
OTEL_SERVICE_NAME="ledger-worker"
```

See `AGENTS.md` for a compact summary of verification commands and known local-infra gotchas.

### Clone

```bash
git clone https://github.com/clodoaldomarques/ledger-worker.git
cd ledger-worker
```

### Start the local infrastructure

```bash
make up          # docker compose up -d --build (infra + ledger-worker)
make docker-logs service=ledger-worker
make down        # docker compose down -v
```

Docker mode is self-contained: Compose starts LocalStack, MockServer, OTel, Zipkin, Prometheus, Redis, Stackport and the worker itself (`clodoaldomarques/ledger-worker:local`). `scripts/docker/localstack/init.sh` creates `balance-sqs-queue`, `balance-sqs-dlq-queue` (redrive `maxReceiveCount=10`) and subscribes the queue to `balances-sns-topic` (SNS envelope, `process_entry` filter on the message body) without depending on Terraform. The worker publishes to MockServer (`LEDGER_EVENTS_API_URL=http://mockserver:1080`), which simulates Ledger Events.

To run the worker on the host, start only the dependencies and use `make run`:

```bash
docker compose up -d localstack mockserver otel-collector zipkin prometheus redis stackport
make run
make send-event   # uses LOCALSTACK_ENDPOINT or awslocal inside the container when aws CLI is absent
```

In the Kubernetes lab, `make apply` only applies the manifests; queues are created by `infra-local` (`make provision`/`make up`). The manifests read `ledger-worker-env` via `envFrom`; `LEDGER_EVENTS_API_URL` points to the real Ledger Events service (`http://ledger-events:5001`). MockServer remains Docker/standalone-only (`http://mockserver:1080`).

### Run the application

Configure the required environment variables and run:

```bash
make run
```

Alternatively, after exporting the variables yourself (the direct command does not load `.env`):

```bash
go run cmd/main.go
```

### Run tests

```bash
go test ./...
```

`make test` also writes `cover.out` and opens the HTML coverage report in a browser:

```bash
make test
```

Run a single test or a single benchmark:

```bash
go test ./internal/core/ledger/application -run TestService_CreateEvent
make bench-one name=BenchmarkCreateEvent_Success
make arch-check
```

Tests are hermetic: they use `httptest` and mocks, so no Docker or LocalStack is required. `make arch-check` fails if the core imports adapters, cloud SDKs, Echo, `config` or transport packages.

### Build the Docker image

The container image is built and published to Docker Hub by GitHub Actions (`.github/workflows/ci.yml`): `v*` tags publish `<version>` and `main` publishes `latest`.

### Deploy to Kubernetes

```bash
make apply
```

This assumes the `aws-credentials` secret and the published `clodoaldomarques/ledger-worker:latest` image exist. The queues come from `infra-local`'s `make provision`.

### Remove the Kubernetes deployment

```bash
make destroy
```

This deletes only the Kubernetes resources; the lab queues are owned by `infra-local`.

## Sending a Test Event

The project provides a Make target for publishing an example `process_entry` event to the `balances-sns-topic`; SNS wraps it in the `Notification` envelope and delivers it to `balance-sqs-queue`:

```bash
make send-event
```

The payload comes from `scripts/docker/localstack/event.json`. The target publishes the event to `balances-sns-topic` using `LOCALSTACK_ENDPOINT` (default `http://localhost:4566`) when the host `aws` CLI is available, or falls back to `docker compose exec -T localstack awslocal`. The queue delivers the SNS-wrapped `process_entry` notification to `balance-sqs-queue`; the MockServer expectation returns `201` for `POST /v1/ledger/events`, so the local Docker flow can run end-to-end.

## Technology Stack

| Technology | Purpose |
|---|---|
| Go | Backend service |
| Amazon SQS | Asynchronous messaging |
| LocalStack | Local AWS environment |
| Terraform | Infrastructure as Code |
| Kubernetes | Container orchestration |
| Docker | Containerization |
| OpenTelemetry | Distributed tracing |
| Prometheus | Metrics |
| Zipkin | Trace visualization |
| Echo | HTTP server |
| GoBreaker | Circuit breaker |
| shopspring/decimal | Financial decimal arithmetic |
| Testify | Testing |
| Core SDK | Shared infrastructure components |

## Engineering Concepts

This project demonstrates practical implementation of:

- Event-driven architecture
- Asynchronous processing
- Microservices communication
- Domain-oriented design
- Separation of domain and infrastructure
- Dependency inversion
- Circuit breaker
- Distributed tracing
- Structured logging
- Graceful shutdown
- Infrastructure as Code
- Containerization
- Kubernetes deployment
- Local cloud simulation

## Versioning

This repository follows Semantic Versioning. The first public release was `v1.0.0`, which consumes `process_entry` SNS notifications from `balances-sns-topic` and maps entry impacts to Ledger Events requests. The current release is `v1.1.0`, which identifies those requests with producer `balances` so Ledger Config can select balances-specific scripts. Tag pushes build and publish `clodoaldomarques/ledger-worker:<version>`, while `main` publishes `latest`. The OpenAPI contract in `api/openapi.yaml` uses the same version.

## Design Decisions

### Why SQS?

SQS decouples event producers from the worker responsible for processing ledger events.

This provides asynchronous processing and allows producers and consumers to evolve independently.

### Why a Circuit Breaker?

The Ledger Events API is an external dependency from the worker's perspective.

The circuit breaker prevents the worker from continuously sending requests to an unhealthy downstream service and allows the failure to be isolated.

### Why Decimal?

Financial amounts should not rely on binary floating-point arithmetic.

The project uses `shopspring/decimal` to represent amounts and fees with decimal semantics.

### Why OpenTelemetry?

The worker participates in a distributed processing flow.

Tracing provides visibility into the relationship between message consumption, domain processing and downstream API calls.

## Reliability Considerations

Asynchronous systems introduce failure scenarios that need to be explicitly considered.

This project uses an SQS queue and a dedicated DLQ to support failure isolation.

Message processing should be designed with idempotency in mind because distributed messaging systems can deliver a message more than once.

The worker therefore treats message processing and downstream operations as distributed-system concerns rather than assuming exactly-once delivery.

## Future Improvements

Possible improvements for the project include:

- Server-side idempotency/deduplication support in Ledger Events for redelivered messages
- Automated integration tests using LocalStack
- End-to-end test scenarios
- Improved Kubernetes deployment strategy (for example, scaling based on queue depth)
- Enhanced metrics around message processing and DLQ depth
- Contract tests between SNS payloads and the Ledger Worker consumer

## Project Status

This project is part of my Go backend engineering portfolio and serves as a practical exploration of event-driven architecture, asynchronous processing, distributed systems and cloud-native infrastructure.

The project is intentionally designed to demonstrate engineering concepts rather than represent a production-ready financial platform.

## Author

**Clodoaldo Marques**

Backend Software Engineer focused on Go, Microservices, Distributed Systems and Cloud-Native architectures.

- GitHub: https://github.com/clodoaldomarques
- LinkedIn: https://www.linkedin.com/in/clodoaldomarques/