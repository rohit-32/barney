SHELL := /bin/bash
BARNEY_DB ?= data/barney.db

.PHONY: build ui test run commit checkpoint clean

# One static binary: the React dashboard is built by Vite, embedded, and
# served by Echo.
ui: web/node_modules
	cd web && npm run build

web/node_modules: web/package.json web/package-lock.json
	cd web && npm install --no-audit --no-fund

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/barneyd ./cmd/barneyd

test:
	go test ./...

run: build
	MODE=all BARNEY_DB=$(BARNEY_DB) ./bin/barneyd

# make commit MSG="feat: ..." — green build, then one logical commit.
commit:
	@test -n "$(MSG)" || (echo 'usage: make commit MSG="feat(scope): summary"' && exit 1)
	go build ./...
	git add -A
	git commit -m "$(MSG)"

# Checkpoint used at regular intervals: tests first, then commit.
checkpoint: test
	@test -n "$(MSG)" || (echo 'usage: make checkpoint MSG="feat(scope): summary"' && exit 1)
	git add -A
	git commit -m "$(MSG)"

clean:
	rm -rf bin web/dist
