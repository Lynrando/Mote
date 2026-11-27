.PHONY: build-web build desktop serve test clean

BINARY := bin/mote
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.2.0-dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

build-web:
	cd web && pnpm install --frozen-lockfile && pnpm build

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/mote

desktop: build
	$(BINARY) desktop

serve:
	go run ./cmd/mote serve --addr 127.0.0.1:5230

test:
	go test -race -count=1 ./...

clean:
	rm -rf bin/
