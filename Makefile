.PHONY: build-web build test dev clean

BINARY := bin/mote
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.1.0-dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

build-web:
	cd web && pnpm install --frozen-lockfile && pnpm build

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/mote

test:
	go test -race -v ./...

dev:
	MOTE_CORS_ORIGINS=http://localhost:5173,http://127.0.0.1:5173 go run ./cmd/mote serve --addr 127.0.0.1:5230 --data ./data

clean:
	rm -rf bin/
