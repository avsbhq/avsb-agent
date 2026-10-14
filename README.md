# avsb-agent

Polyglot HTTP gateway for the [A vs B](https://app.avsb.cloud) feature flag platform.

`avsb-agent` is a Go-based sidecar that exposes the A vs B evaluation engine over a REST API and SSE stream. Languages without a native SDK, or services that want a single shared eval surface across many runtimes, make HTTP calls to the agent instead of embedding the SDK directly.

The agent ships as a single static binary. The production Docker image is built from `gcr.io/distroless/static-debian12` and weighs under 15 MB.

Typical deployment patterns: sidecar container (same pod as the app), shared-pod service, or standalone service behind a load balancer.

---

## Install

### Docker (recommended)

```bash
docker run --rm -p 8080:8080 \
  -e AVSB_SDK_KEY=$AVSB_SDK_KEY \
  -e AVSB_DATAFILE_URL=https://cdn.avsb.cloud/$AVSB_SDK_KEY/datafile.json \
  ghcr.io/avsbhq/avsb-agent:latest
```

The datafile URL is always `https://cdn.avsb.cloud/<SDK key>/datafile.json`, with the SDK key of the environment you want (Environments, in the project sidebar of the dashboard). Check it before you start the agent: `curl -i https://cdn.avsb.cloud/$AVSB_SDK_KEY/datafile.json` should answer `200`.

### Binary

```bash
# macOS
curl -Lo avsb-agent https://github.com/avsbhq/avsb-agent/releases/latest/download/avsb-agent-darwin-arm64
chmod +x avsb-agent && sudo mv avsb-agent /usr/local/bin/

# Linux amd64
curl -Lo avsb-agent https://github.com/avsbhq/avsb-agent/releases/latest/download/avsb-agent-linux-amd64
chmod +x avsb-agent && sudo mv avsb-agent /usr/local/bin/

avsb-agent --help
```

### Build from source

```bash
cd packages/avsb-agent
go vet ./...
go test ./...
go build -o /tmp/avsb-agent ./cmd/avsb-agent

# Docker
docker build \
  --build-arg AVSB_AGENT_VERSION=$(git describe --tags --always) \
  -t avsbhq/avsb-agent:dev \
  .
```

---

## Configuration

Every setting is an environment variable. The agent refuses to start when one is malformed: a port outside 1 to 65535, an unknown log level, a polling interval that is not a positive whole number, or only one half of the TLS pair.

| Variable | Required | Default | Description |
|---|---|---|---|
| `AVSB_PORT` | no | `8080` | Listener port. |
| `AVSB_SDK_KEY` | yes (prod) | empty | Required value for `X-Avsb-Sdk-Key` header. Empty disables auth (local dev only). |
| `AVSB_DATAFILE_URL` | yes | empty | URL polled for the flag datafile: `https://cdn.avsb.cloud/<SDK key>/datafile.json`. Without it, every `/v1/*` endpoint returns 503. |
| `AVSB_POLL_INTERVAL_SECONDS` | no | `30` | Polling interval. Exponential backoff applies on failures. |
| `AVSB_COLLECT_ENDPOINT` | no | datafile value | Overrides the analytics endpoint declared in the datafile. |
| `AVSB_TLS_CERT` | no | empty | Path to TLS certificate (PEM). Set alongside `AVSB_TLS_KEY` for in-process TLS. |
| `AVSB_TLS_KEY` | no | empty | Path to TLS private key (PEM). |
| `AVSB_LOG_LEVEL` | no | `info` | One of `debug`, `info`, `warn`, `error`. |

---

## REST endpoints

All `/v1/*` endpoints require the `X-Avsb-Sdk-Key` header. The `/metrics` and `/healthz` endpoints are unauthenticated to make orchestration probes simple.

### `POST /v1/decide`

Evaluate a single flag for a given context. Returns the unified `Flag<T>` envelope (spec §2.2).

```bash
curl -X POST http://localhost:8080/v1/decide \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "flagKey": "checkout_v2",
    "defaultValue": false,
    "context": { "kind": "user", "key": "u_123", "plan": "pro" }
  }'
```

Response:

```json
{
  "value": true,
  "variationKey": "on",
  "source": "rule",
  "ruleId": "r_abc",
  "ruleType": "ab_test",
  "reasons": ["matched audience: paid-users"],
  "evaluatedAt": 1717000000000,
  "durationMicros": 42
}
```

The agent answers the same value, source and rule id as every A vs B SDK for the same datafile and context. Its test suite replays the shared conformance corpus (`internal/evaluator/testdata`, refreshed with `npm run vendor` in `packages/avsb-conformance`) to keep it that way. That covers commerce audience conditions (cart value, viewed products, purchase history), the `is` / `is_not` / `does_not_contain` / `does_not_exist` operator spellings, holdouts, and bandit rules. The agent holds no trained bandit models, so a bandit rule serves the same deterministic cold-start action an SDK serves without a model store.

Multi-context evaluation:

```bash
curl -X POST http://localhost:8080/v1/decide \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "flagKey": "enterprise_dashboard",
    "defaultValue": false,
    "context": {
      "kind": "multi",
      "user": { "kind": "user", "key": "u_123" },
      "organization": { "kind": "organization", "key": "org_456", "tier": "enterprise" }
    }
  }'
```

### `POST /v1/track`

Queue a conversion event for batch forwarding to the analytics endpoint.

```bash
curl -X POST http://localhost:8080/v1/track \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "eventKey": "purchase",
    "context": { "kind": "user", "key": "u_123" },
    "payload": { "value": 99.0, "properties": { "sku": "PRO_ANNUAL" } }
  }'
```

Returns `202 Accepted` immediately. Forwarding errors are logged but never fail the API call.

### `POST /v1/override/user`

Set a per-user runtime override. Overrides are in-memory and are cleared on restart.

```bash
curl -X POST http://localhost:8080/v1/override/user \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{ "flagKey": "checkout_v2", "userId": "u_qa", "variationKey": "on" }'
```

### `POST /v1/override/global`

Set a global override (applies to all contexts):

```bash
curl -X POST http://localhost:8080/v1/override/global \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{ "flagKey": "maintenance_mode", "variationKey": "on" }'
```

### `POST /v1/lookup`

Look up a sticky bucket assignment for a context key and flag:

```bash
curl -X POST http://localhost:8080/v1/lookup \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{ "userId": "u_123", "flagKey": "checkout_v2" }'
```

Returns `{ "variationId": "var_on", "ruleId": "r1", "ruleType": "ab_test", "assignedAt": 1717000000000 }` or `null`.

### `POST /v1/save`

Persist a sticky bucket assignment:

```bash
curl -X POST http://localhost:8080/v1/save \
  -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "userId": "u_123",
    "flagKey": "checkout_v2",
    "assignment": { "variationId": "var_on", "ruleId": "r1", "ruleType": "ab_test", "assignedAt": 1717000000000 }
  }'
```

The built-in store is in-memory. Drop in a durable backend by configuring the agent to proxy `/v1/lookup` and `/v1/save` to your Redis or DynamoDB instance.

### `GET /v1/config`

Returns agent status including version, datafile version, last poll time, and health:

```bash
curl -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" http://localhost:8080/v1/config
```

```json
{
  "agentVersion": "v1.2.3",
  "datafileVersion": "2",
  "datafilePublishedAt": "2024-01-01T00:00:00Z",
  "datafilePolledAt": 1717000000000,
  "healthy": true
}
```

### `GET /v1/datafile`

Returns the raw cached datafile JSON. Useful for auditing what the agent is currently evaluating against:

```bash
curl -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" http://localhost:8080/v1/datafile
```

---

## SSE notifications

Clients can subscribe to real-time datafile update events:

```bash
curl -N -H "X-Avsb-Sdk-Key: $AVSB_SDK_KEY" \
  http://localhost:8080/v1/notifications/event-stream
```

Each update emits:

```
data: {"type":"datafile_updated","publishedAt":"2024-01-01T00:00:00Z","sdkKey":"sdk_production_..."}
```

Heartbeats every 15 seconds keep proxies from closing idle streams:

```
: heartbeat
```

Events are best-effort: clients should treat them as cache-busting hints, not as a guaranteed delivery journal. Always re-fetch the datafile on receiving a `datafile_updated` event.

---

## Security

### Authentication

Every `/v1/*` request must include `X-Avsb-Sdk-Key: $AVSB_SDK_KEY`. The header is matched in constant time so mismatched keys cannot be inferred from response timing.

| Scenario | Response |
|---|---|
| Missing header | `401 {"error":"missing_sdk_key"}` |
| Wrong key | `401 {"error":"invalid_sdk_key"}` |
| Empty `AVSB_SDK_KEY` config | All requests allowed (dev mode; log warning at start) |

### TLS

The recommended production deployment terminates TLS at the load balancer (Caddy, Envoy, ALB) and runs the agent over plain HTTP inside the pod or VPC. For in-process TLS, set `AVSB_TLS_CERT` and `AVSB_TLS_KEY` to PEM paths on disk.

### mTLS (optional)

For mutual TLS between the agent and upstream datastores, configure your service mesh (Istio, Linkerd) at the infrastructure layer. The agent itself does not configure client certificates but cooperates with sidecar mTLS proxies transparently.

---

## Deployment patterns

### Sidecar container (Kubernetes)

Add the agent as a sidecar in your pod. The app communicates with it over the loopback interface, so no TLS is needed between app and agent.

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
          valueFrom:
            secretKeyRef:
              name: avsb-secrets
              key: sdk-key
        - name: AVSB_DATAFILE_URL
          # $(AVSB_SDK_KEY) is expanded by Kubernetes from the variable above.
          value: https://cdn.avsb.cloud/$(AVSB_SDK_KEY)/datafile.json
      ports:
        - containerPort: 8080
      readinessProbe:
        httpGet:
          path: /healthz
          port: 8080
        initialDelaySeconds: 2
        periodSeconds: 5
      resources:
        requests: { cpu: "50m", memory: "32Mi" }
        limits:   { cpu: "200m", memory: "64Mi" }
```

### Shared-pod service (multiple app containers, one agent)

When multiple app containers run in the same pod, they all point to `http://localhost:8080`. The agent evaluates the same in-memory datafile for all of them, keeping flag values consistent within the pod.

### Standalone service

Front the agent with a load balancer and share it across multiple app deployments. Use a Horizontal Pod Autoscaler keyed on `avsb_decide_duration_micros_histogram` p99 latency to scale under flag-heavy workloads.

---

## Observability

### Prometheus metrics: `/metrics`

```bash
curl http://localhost:8080/metrics
```

Key counters and histograms:

| Metric | Type | Description |
|---|---|---|
| `avsb_decisions_total` | counter | Per-decision count, labeled by `flag_key` and `source` |
| `avsb_decide_duration_micros` | histogram | Decide latency distribution |
| `avsb_datafile_polls_total` | counter | Poll attempts, labeled by `status` (success/failure) |
| `avsb_events_tracked_total` | counter | Track events queued |
| `avsb_events_flushed_total` | counter | Track events successfully forwarded |

### Health check: `/healthz`

```bash
curl http://localhost:8080/healthz
# 200 OK: {"status":"healthy","datafileAge":12345}
# 503: {"status":"degraded","reason":"datafile_stale"}
```

The probe returns `503` when the cached datafile is more than two polling intervals old. Wire this to your orchestrator's liveness probe.

### Logs

Logs are pino-style JSON lines on stdout. Each entry contains `time`, `level`, `msg`, and structured fields. Pipe to Loki, Stackdriver, or any JSON-aware log shipper without transformation:

```json
{"time":"2024-01-01T00:00:00Z","level":"info","msg":"datafile updated","publishedAt":"2024-01-01T00:00:00Z","flagCount":42}
{"time":"2024-01-01T00:00:01Z","level":"debug","msg":"decide","flagKey":"checkout_v2","source":"rule","durationMicros":38}
```

Set `AVSB_LOG_LEVEL=debug` to see per-decision logs. Use `info` in production.
