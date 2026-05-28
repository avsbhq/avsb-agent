# avsb-agent

`avsb-agent` is a small Go HTTP gateway that exposes the A vs B SDK to
polyglot services. Languages without a native SDK (or services that
want a single shared eval surface across many languages) make REST
calls to the agent instead of embedding the SDK directly. The agent
ships as one static binary; the production image is built from
`gcr.io/distroless/static-debian12` and weighs under 15 MB.

The agent runs as a sidecar container next to your app or as a
standalone service behind a load balancer. It keeps the latest
datafile in memory, polls the upstream datafile URL on a configurable
interval, evaluates flags against the kinded `EvalContext` defined in
the SDK spec, and forwards `track` events to the configured analytics
endpoint. Because there is no per-language SDK for every runtime today,
the agent fills the gap for shops running Rust, Crystal, Elixir, Erlang,
COBOL, or any language with an HTTP client.

## Quickstart

```bash
docker run --rm -p 8080:8080 \
  -e AVSB_SDK_KEY=$AVSB_SDK_KEY \
  -e AVSB_DATAFILE_URL=https://cdn.avsb.cloud/datafile/prod.json \
  ghcr.io/avsbhq/avsb-agent:latest
```

The container exposes port 8080. Pass `AVSB_PORT` to bind a different
port. With both `AVSB_SDK_KEY` and `AVSB_DATAFILE_URL` set, the agent
warms its cache on the first poll and starts answering decisions
within a few hundred milliseconds.

## Configuration

Every knob is an environment variable. The agent refuses to start when
a required variable is malformed.

| Variable | Required | Default | Description |
|---|---|---|---|
| `AVSB_PORT` | no | `8080` | Listener port. |
| `AVSB_SDK_KEY` | yes (prod) | empty | Required client header value. Empty disables auth — intended for local dev only. |
| `AVSB_DATAFILE_URL` | yes | empty | URL polled for the flag datafile. Without it, the agent returns 503 on every endpoint. |
| `AVSB_POLL_INTERVAL_SECONDS` | no | `30` | Poll interval. Exponential backoff applies on failures. |
| `AVSB_COLLECT_ENDPOINT` | no | datafile value | Overrides the analytics endpoint declared in the datafile. |
| `AVSB_TLS_CERT`, `AVSB_TLS_KEY` | no | empty | Both required to terminate TLS in-process. Otherwise terminate TLS upstream. |
| `AVSB_LOG_LEVEL` | no | `info` | One of `debug`, `info`, `warn`, `error`. |

## Endpoints

All `/v1/*` endpoints require the `X-Avsb-Sdk-Key` header. The
`/metrics` and `/healthz` endpoints are unauthenticated to make
orchestration probes simple.

### `POST /v1/decide`

```bash
curl -X POST http://localhost:8080/v1/decide \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "flagKey": "checkout-v2",
    "defaultValue": false,
    "context": {"kind": "user", "key": "u_123", "plan": "pro"}
  }'
```

Returns the unified `Flag<T>` envelope from spec §2.2, including
`source`, `variationKey`, `ruleId`, and structured `reasons`.

### `POST /v1/track`

```bash
curl -X POST http://localhost:8080/v1/track \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "eventKey": "purchase",
    "payload": {"value": 99.0, "properties": {"sku": "A"}}
  }'
```

The agent forwards the event to the analytics endpoint asynchronously
and returns 202 immediately. Forwarding errors are logged but never
fail the API call.

### `POST /v1/override/user`, `POST /v1/override/global`

```bash
curl -X POST http://localhost:8080/v1/override/user \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{"flagKey":"checkout-v2","userId":"u_qa","variationKey":"on"}'
```

Overrides are in-memory and persist for the agent's process lifetime.
Restart the container to clear them.

### `POST /v1/lookup`, `POST /v1/save`

Sticky-bucket assignments backed by an in-memory map. Drop in a
durable backend by replacing the lookup/save handlers with a proxy to
your sticky store.

### `GET /v1/config`

```bash
curl -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" http://localhost:8080/v1/config
# { "version": "v1.2.3", "sdkVersion": "2", "datafilePolledAt": 1717000000000, "healthy": true }
```

### `GET /v1/datafile`

Returns the raw cached datafile JSON verbatim so consumers can audit
what the agent is evaluating against.

### `SSE /v1/notifications/event-stream`

```bash
curl -N -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  http://localhost:8080/v1/notifications/event-stream
```

Emits one `data: {"type":"datafile_updated","publishedAt":...}` frame
each time a fresh datafile is fetched. Heartbeats every 15 seconds
keep proxies from closing idle streams. Events are best-effort —
clients should treat them as cache-busting hints, not as a guaranteed
journal.

## Observability

### `/metrics`

```bash
curl http://localhost:8080/metrics
```

Emits Prometheus text format. The hot counters are:

- `avsb_decisions_total{flagKey, source}` — incremented per decision
- `avsb_decide_duration_micros_histogram` — decide latency distribution
- `avsb_datafile_polls_total{status}` — `status=success|failure`

### Logs

Logs are pino-style JSON lines on stdout. Each entry contains `time`,
`level`, `msg`, and any structured fields attached via `With(...)`.
Pipe to Loki, Stackdriver, or any JSON-aware log shipper without
transformation.

## Deploy

### Sidecar container

Add the agent as a sidecar in your pod and point your application at
`http://localhost:8080`. The agent shares the pod network namespace so
no TLS is required between app and agent.

```yaml
spec:
  containers:
    - name: app
      image: my-app:latest
      env:
        - name: AVSB_AGENT_URL
          value: http://localhost:8080
    - name: avsb-agent
      image: ghcr.io/avsbhq/avsb-agent:latest
      env:
        - name: AVSB_SDK_KEY
          valueFrom: { secretKeyRef: { name: avsb, key: sdk-key } }
        - name: AVSB_DATAFILE_URL
          value: https://cdn.avsb.cloud/datafile/prod.json
      ports:
        - containerPort: 8080
      readinessProbe:
        httpGet: { path: /healthz, port: 8080 }
```

### Standalone service

Front the agent with a load balancer and have multiple app instances
share it. Use a Horizontal Pod Autoscaler against CPU or
`avsb_decide_duration_micros_histogram` p99 latency.

## Authentication

Every `/v1/*` request must include `X-Avsb-Sdk-Key: $AVSB_SDK_KEY`.
The header is matched in constant time against the configured key so
mismatched keys cannot be inferred from response timing. A missing or
mismatched header returns `401 {"error":"missing_sdk_key"}` or
`401 {"error":"invalid_sdk_key"}`. The `/metrics` and `/healthz`
endpoints are intentionally unauthenticated to keep orchestration
probes simple.

## TLS

In production, the recommended deployment terminates TLS at the load
balancer (Caddy, Envoy, ALB) and runs the agent over plain HTTP inside
the pod or VPC. The agent also supports in-process TLS: set
`AVSB_TLS_CERT` and `AVSB_TLS_KEY` to paths on disk and the agent will
call `ListenAndServeTLS` instead of `ListenAndServe`. Use this when you
cannot terminate TLS upstream.

## Build from source

```bash
cd packages/avsb-agent
go vet ./...
go test ./...
go build -o /tmp/avsb-agent ./cmd/avsb-agent

docker build \
  --build-arg AVSB_AGENT_VERSION=$(git describe --tags --always) \
  -t avsbhq/avsb-agent:dev \
  .
```

The Docker image is built from `gcr.io/distroless/static-debian12`
and contains only the static binary; the final image is under 15 MB.
