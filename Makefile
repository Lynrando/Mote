.PHONY: build desktop serve test package-macos clean

BINARY := bin/mote
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.2.0-dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/mote

desktop: build
	$(BINARY) desktop

serve:
	go run ./cmd/mote serve --addr 127.0.0.1:5230

test:
	go test -race -count=1 ./...

package-macos:
	./scripts/package_macos.sh --version "$(VERSION)" --commit "$(COMMIT)"

clean:
	rm -rf bin/ dist/
