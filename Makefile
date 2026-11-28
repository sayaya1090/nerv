.PHONY: build test test-race vet fmt clean

BINARY := nerv

build:
	CGO_ENABLED=0 go build -o $(BINARY) ./cmd/nerv

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -f $(BINARY) coverage.out

.PHONY: console console-build
console-build:
	cd clients/web/ui && ./gradlew assembleConsole

console: console-build
	go run ./cmd/nerv-web -static clients/web/ui/build/console
