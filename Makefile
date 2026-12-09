.PHONY: build lint test

build:
	go build -o hue-cli ./cmd/hue-cli

lint:
	@test -z "$$(gofmt -l .)" || (echo "Run gofmt -w ."; exit 1)
	go vet ./...

test:
	go test -race ./...
