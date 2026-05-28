# syntax=docker/dockerfile:1.6

# ---- Stage 1: build the static binary ----------------------------------
FROM golang:1.21-alpine AS builder
WORKDIR /src

# Cache the module manifest first so dependency resolution layers
# survive source edits.
COPY go.mod ./
RUN go mod download

COPY . .

# Inject the build version at link time when AVSB_AGENT_VERSION is
# passed via --build-arg. Falls back to "dev" otherwise.
ARG AVSB_AGENT_VERSION=dev

# CGO disabled + static linker flags produce a single binary that runs
# on the distroless base image without any libc.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags "-s -w -X github.com/avsbhq/avsb-agent/internal/config.defaultVersion=${AVSB_AGENT_VERSION}" \
    -o /out/avsb-agent \
    ./cmd/avsb-agent

# ---- Stage 2: minimal runtime image ------------------------------------
FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.title="avsb-agent"
LABEL org.opencontainers.image.source="https://github.com/avsbhq/avsb"
LABEL org.opencontainers.image.description="A vs B polyglot REST gateway"

COPY --from=builder /out/avsb-agent /avsb-agent

EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/avsb-agent"]
