# Build the React dashboard, embed it in the Go binary, ship one container.
FROM node:22-alpine AS ui
WORKDIR /ui
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /ui/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/barneyd ./cmd/barneyd

FROM debian:bookworm-slim AS runtime
# Chrome lets the profiler and the assistant read JS-built sites. Set
# BARNEY_CDP_URL to use an external browser instead and keep the image small.
RUN apt-get update && apt-get install -y --no-install-recommends \
      chromium ca-certificates fonts-liberation \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -r -u 65532 -m barney
WORKDIR /app
COPY --from=build /out/barneyd /usr/local/bin/barneyd
VOLUME ["/data"]
ENV BARNEY_DB=/data/barney.db BIND_HOST=0.0.0.0 PORT=8181 MODE=all
EXPOSE 8181
ENTRYPOINT ["/usr/local/bin/barneyd"]
