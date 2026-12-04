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

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/barneyd /usr/local/bin/barneyd
VOLUME ["/data"]
ENV BARNEY_DB=/data/barney.db BIND_ADDR=0.0.0.0:8080 MODE=all
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/barneyd"]
