# AGENTS.md

## Verify
- `go test ./...` is hermetic (httptest + gomock); no Docker/LocalStack needed. For one test: `go test ./internal/core/ledger/application -run TestService_CreateEvent`.
- `make arch-check` (core must not import adapters, cloud SDKs, Echo, `config` or transport packages) must pass along with `go test ./...`, `go build ./...` and `go vet ./...`.
- Avoid bare `make test`: it also runs `go tool cover -html=cover.out`, which opens a browser. Use raw `go test` commands for automated runs.
- Benchmarks live in `internal/core/ledger/application/bench_test.go`; `make bench-one name=BenchmarkCreateEvent_Success` runs a single one. `make profile-*` targets open pprof/trace UIs.
- There is no linter or formatter config; CI (`.github/workflows/ci.yml`) runs build, vet, tests and `arch-check`, then builds and publishes `clodoaldomarques/ledger-worker` to Docker Hub (`latest` on `main`, exact version on `v*` tags). Locally use `gofmt -l .` and `go vet ./...`. The Makefile is the only task runner.

## Wiring
- `cmd/main.go` is the only composition root: it builds config, `LedgerEventsApi`, `application.Service`, the core-sdk SQS client, the SQS adapter and the Echo server, then injects them. SIGINT/SIGTERM triggers a 25s graceful shutdown (`s.Shutdown`, `con.Close`, `otel.Shutdown`).
- Message path: `adapters/inbound/sqs.Consumer.Handle` → `buildLedgerEvent` (accepts only the SNS `Notification` envelope wrapping the `balances-api` event; only `process_entry` is processed, other event types are acknowledged and ignored) → `ports.ProcessEventUseCase` (`core/ledger/application.Service.CreateEvent`) → `ports.LedgerEventPublisher` (`adapters/outbound/ledger-api.LedgerEventsApi.CreateEvent`) → `POST {LEDGER_EVENTS_API_URL}/v1/ledger/events`.
- The API client and circuit breaker are created once in `cmd/main.go`, shared across messages and closed via `Consumer.Close()` on shutdown; breaker trips after >5 failures (15s), with 3 retries on `429`/`5xx`/network errors and `Idempotency-Key` sent as the correlation id.
- `internal/core/ledger/domain` holds only the `Event` model; generated mocks for the three ports live in `internal/core/ledger/ports/mock.go`.

## Config and Make
- `config.New()` is a `sync.Once` singleton; `With...` options mutate the shared instance, so a test that changes config leaks it into later tests in the same package.
- `.env` is gitignored; copy `.env.example` to `.env`. `make run` does `export $(cat .env | xargs)` and Compose loads it via `env_file`. Set `APP_PORT` (5002), `AWS_ADDRESS`, `AWS_REGION`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `BALANCE_QUEUE`, `BALANCE_QUEUE_DLQ`, `LEDGER_EVENTS_API_URL`, `OTEL_*`.
- Image build/publish is done by GitHub Actions (`.github/workflows/ci.yml`); the Makefile no longer has `build`/`push`/`publish`/`version` targets.

## Local infra and mocks
- Docker standalone: `make up` / `make docker-up` = `docker compose up -d --build`, starting the infra **and** `ledger-worker` (image `clodoaldomarques/ledger-worker:local`). `make down` / `make docker-down` = `docker compose down -v`.
- `scripts/docker/localstack/init.sh` creates `balance-sqs-queue`, `balance-sqs-dlq-queue` (redrive `maxReceiveCount=10`) and the `balances-sns-topic` subscription (SNS envelope, `process_entry` filter on the message body) through LocalStack's `ready.d` hook, so Docker mode does not need Terraform. Compose loads `.env` and overrides AWS/OTel/queue URLs to container names; `LEDGER_EVENTS_API_URL` points at `http://mockserver:1080`.
- `balance-sqs-queue` is dedicated to the ledger worker; `balances-worker` consumes `balances-sqs-queue`. Both are subscribed to `balances-sns-topic` (fan-out). `infra-local` provisions the lab subscription.
- Kubernetes: `make apply` only runs `kubectl apply -f scripts/k8s/`; `balance-sqs-queue`/`balance-sqs-dlq-queue` are provisioned by `infra-local` (`make provision`/`make up`). `scripts/terraform/` is reference-only. The ConfigMap `ledger-worker-env` mirrors `.env` and is consumed with `envFrom`; `LEDGER_EVENTS_API_URL` points to the real Ledger Events service (`http://ledger-events:5001`), while MockServer (`http://mockserver:1080`) is used only by Docker/unit mode.
- `make send-event` uses `LOCALSTACK_ENDPOINT` (default `http://localhost:4566`) when the host `aws` CLI exists, and falls back to `docker compose exec localstack awslocal` otherwise.
- mockserver (`:1080`) defines `POST /v1/ledger/events` → 201 besides `GET /v1/ledger/config/...`. The same expectations are mirrored in `infra-local/minikube/mockserver/configmap.yaml` for Kubernetes.
- Regenerate mocks with `go generate ./internal/core/ledger/...` using `mockgen` v0.6.x from `go.uber.org/mock`; the generated file imports `go.uber.org/mock/gomock`. The legacy `github.com/golang/mock` dependency was removed.
- `buildLedgerEvent` validates `correlation_id`, `processing_code`, `program_id` and `impacts`, maps each impact to `Amounts[balance]` (CREDIT positive, DEBIT negative, summed per balance) and sends an empty `Fees` map; malformed messages return `ErrInvalidMessage`, while non-`process_entry` events return `ErrIgnoredEvent` and are acknowledged in `Handle`.
