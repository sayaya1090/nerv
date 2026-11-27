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
