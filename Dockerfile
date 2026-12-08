# Build once, ship three binaries from the same tree.
FROM golang:1.26-alpine AS build
WORKDIR /src

RUN apk add --no-cache ca-certificates

# Dependencies first, so a code change does not re-download the module cache.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api    ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ce     ./cmd/ce

# The runtime images carry the seed and config files, which are read at startup, plus
# the migrations (also embedded in the binary) and the golden sets for `ce eval`.
FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 10001 corpoethics
WORKDIR /app
COPY --from=build /out/ /usr/local/bin/
COPY seed/ /app/seed/
COPY config/ /app/config/
COPY migrations/ /app/migrations/
COPY api/ /app/api/
COPY testdata/golden/ /app/testdata/golden/
RUN mkdir -p /data/raw && chown -R corpoethics /data
USER corpoethics
ENV RAW_DIR=/data/raw SEED_DIR=/app/seed SCORING_CONFIG=/app/config/scoring.yaml NARRATIVE_CONFIG=/app/config/narrative.yaml LLM_TASKS_CONFIG=/app/config/llm_tasks.yaml LLM_PRICES_CONFIG=/app/config/llm_prices.yaml

FROM runtime AS api
EXPOSE 8080
# busybox wget ships with alpine, so the check needs no extra package.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/readyz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/api"]

FROM runtime AS worker
ENTRYPOINT ["/usr/local/bin/worker"]

FROM runtime AS ce
ENTRYPOINT ["/usr/local/bin/ce"]
