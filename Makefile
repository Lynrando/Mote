.PHONY: build build-cli install-cli install-skill desktop serve test package-macos clean

BINARY     := bin/mote
CLI_BINARY := bin/mote-cli
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.0.1-dev")
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS    := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/mote

build-cli:
	mkdir -p bin
	CGO_ENABLED=0 go build -tags cli -trimpath -ldflags="$(LDFLAGS)" -o $(CLI_BINARY) ./cmd/mote

install-cli:
	./scripts/install_cli.sh --from-source

install-skill:
	CGO_ENABLED=0 go run -tags cli ./cmd/mote skill install

desktop: build
	$(BINARY) desktop

serve:
	go run ./cmd/mote serve --addr 127.0.0.1:5230

test:
	go test -race -count=1 ./...
	go test -count=1 -tags cli ./cmd/mote

package-macos:
	./scripts/package_macos.sh --version "$(VERSION)" --commit "$(COMMIT)"

clean:
	rm -rf bin/ dist/
