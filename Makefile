.PHONY: build lint test

build:
	go build -o hue-cli .

lint:
	@test -z "$$(gofmt -l *.go)" || (echo "Run gofmt -w *.go"; exit 1)
	go vet ./...

test:
	go test -race ./...
