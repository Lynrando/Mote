.PHONY: build-sidecar build-cli build-desktop dev-desktop package-macos install-cli install-skill serve test bench clean

SIDECAR_BINARY := bin/mote-sidecar
CLI_BINARY     := bin/mote
VERSION        ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "1.0.10-electron")
COMMIT         ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS        := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

build-sidecar:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(SIDECAR_BINARY) ./cmd/mote-sidecar

build-cli:
	mkdir -p bin
	CGO_ENABLED=0 go build -tags cli -trimpath -ldflags="$(LDFLAGS)" -o $(CLI_BINARY) ./cmd/mote

build-desktop: build-sidecar
	cd desktop && pnpm run build

dev-desktop: build-sidecar
	cd desktop && pnpm run start

package-macos:
	cd desktop && VERSION="$(VERSION)" pnpm run package:mac

install-cli:
	./scripts/install_cli.sh --from-source

install-skill:
	CGO_ENABLED=0 go run ./cmd/mote skill install

serve:
	go run ./cmd/mote serve --addr 127.0.0.1:5230

test:
	go test -race -count=1 ./...
	CGO_ENABLED=0 go test -count=1 -tags cli ./cmd/mote
	cd desktop && pnpm run typecheck && pnpm run test

bench:
	node scripts/bench_electron_vs_mygo.mjs

clean:
	rm -rf bin/ dist/ desktop/dist/ desktop/dist-electron/ desktop/release/
