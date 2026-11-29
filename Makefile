VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.buildVersion=$(VERSION) -X main.buildCommit=$(COMMIT) -X main.buildDate=$(DATE)

PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

BINARY := nerv
WEB_BINARY := nerv-web

.PHONY: build build-embedded install test test-race vet fmt clean console console-build console-demo

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/nerv
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(WEB_BINARY) ./cmd/nerv-web

build-embedded: console-build
	find cmd/nerv-web/console -mindepth 1 ! -name README.md -delete
	cp -R clients/web/ui/build/console/. cmd/nerv-web/console/
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/nerv
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(WEB_BINARY) ./cmd/nerv-web
	find cmd/nerv-web/console -mindepth 1 ! -name README.md -delete

install: build-embedded
	mkdir -p "$(BINDIR)"
	install -m 0755 $(BINARY) "$(BINDIR)/$(BINARY).tmp"
	install -m 0755 $(WEB_BINARY) "$(BINDIR)/$(WEB_BINARY).tmp"
	install -m 0755 scripts/nerv-https-renew.sh "$(BINDIR)/nerv-https-renew.tmp"
	@if [ "$$(uname -s)" = "Darwin" ] && command -v codesign >/dev/null 2>&1; then \
		codesign --force -s - "$(BINDIR)/$(BINARY).tmp" >/dev/null 2>&1 || true; \
		codesign --force -s - "$(BINDIR)/$(WEB_BINARY).tmp" >/dev/null 2>&1 || true; \
	fi
	mv -f "$(BINDIR)/$(BINARY).tmp" "$(BINDIR)/$(BINARY)"
	mv -f "$(BINDIR)/$(WEB_BINARY).tmp" "$(BINDIR)/$(WEB_BINARY)"
	mv -f "$(BINDIR)/nerv-https-renew.tmp" "$(BINDIR)/nerv-https-renew"
	rm -f $(BINARY) $(WEB_BINARY)

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -f $(BINARY) $(WEB_BINARY) coverage.out
	find cmd/nerv-web/console -mindepth 1 ! -name README.md -delete

console-build:
	cd clients/web/ui && ./gradlew assembleConsole

console: console-build
	go run ./cmd/nerv-web -static clients/web/ui/build/console

# 가짜 API로 동작하는 정적 데모를 만들어 http://127.0.0.1:18571/nerv/ 에서 엽니다.
console-demo: console-build
	cd clients/web/ui && node demo/build-demo.mjs build/console build/demo /nerv
	rm -rf /tmp/nerv-demo-site && mkdir -p /tmp/nerv-demo-site && ln -s "$(CURDIR)/clients/web/ui/build/demo" /tmp/nerv-demo-site/nerv
	@echo "demo: http://127.0.0.1:18571/nerv/  (관리자 demo-manager / 열람자 demo-viewer)"
	python3 -m http.server 18571 --bind 127.0.0.1 --directory /tmp/nerv-demo-site
