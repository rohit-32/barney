SHELL := /bin/bash
BARNEY_DB ?= data/barney.db

.PHONY: build test run clean

# One static binary. The dashboard and tracker are embedded; there is no
# frontend build step.
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/barneyd ./cmd/barneyd

test:
	go test ./...

run: build
	MODE=all BARNEY_DB=$(BARNEY_DB) ./bin/barneyd

clean:
	rm -rf bin
