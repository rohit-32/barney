# One static binary; HTML stays in docs/ and is not baked in.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/barneyd ./cmd/barneyd

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/barneyd /usr/local/bin/barneyd
VOLUME ["/data"]
ENV BARNEY_DB=/data/barney.db BIND_ADDR=0.0.0.0:8080 MODE=all
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/barneyd"]
