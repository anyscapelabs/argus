.PHONY: build test vet fmt check run clean

BIN=argus

build:
	go build -o $(BIN) ./cmd/argus

test:
	go test ./... -race

vet:
	go vet ./...

fmt:
	gofmt -w .

check: fmt vet test build

run:
	go run ./cmd/argus

clean:
	rm -f $(BIN)
