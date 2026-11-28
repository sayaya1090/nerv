.PHONY: build test test-race vet fmt clean

BINARY := nerv
WEB_BINARY := nerv-web

build:
	CGO_ENABLED=0 go build -o $(BINARY) ./cmd/nerv
	CGO_ENABLED=0 go build -o $(WEB_BINARY) ./cmd/nerv-web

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

.PHONY: console console-build
console-build:
	cd clients/web/ui && ./gradlew assembleConsole

console: console-build
	go run ./cmd/nerv-web -static clients/web/ui/build/console

.PHONY: console-demo
# 가짜 API로 동작하는 정적 데모를 만들어 http://127.0.0.1:18571/nerv/ 에서 엽니다.
console-demo: console-build
	cd clients/web/ui && node demo/build-demo.mjs build/console build/demo /nerv
	rm -rf /tmp/nerv-demo-site && mkdir -p /tmp/nerv-demo-site && ln -s "$(CURDIR)/clients/web/ui/build/demo" /tmp/nerv-demo-site/nerv
	@echo "demo: http://127.0.0.1:18571/nerv/  (관리자 demo-manager / 열람자 demo-viewer)"
	python3 -m http.server 18571 --bind 127.0.0.1 --directory /tmp/nerv-demo-site
