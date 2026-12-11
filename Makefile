GO ?= go
BINDIR ?= bin
DISTDIR ?= dist
LDFLAGS := -s -w

PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.PHONY: all build build-cerera build-cereractl test test-race vet fmt check ci release clean

all: build

build: build-cerera build-cereractl

build-cerera:
	mkdir -p $(BINDIR)
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BINDIR)/cerera ./cmd/cerera

build-cereractl:
	mkdir -p $(BINDIR)
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BINDIR)/cereractl ./cmd/cereractl

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

check:
	$(GO) run ./scripts/check_core_imports.go

ci: vet check test-race

release: clean
	@set -e; for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		ext=""; if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		for cmd in cerera cereractl; do \
			out="$(DISTDIR)/$${cmd}_$${os}_$${arch}$$ext"; \
			echo "building $$out"; \
			mkdir -p $(DISTDIR); \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o "$$out" "./cmd/$$cmd"; \
		done; \
	done

clean:
	rm -rf $(BINDIR) $(DISTDIR)
