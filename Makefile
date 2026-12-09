.PHONY: build completions lint test

build:
	go build -o hue-cli ./cmd/hue-cli

completions:
	mkdir -p completions
	go run ./cmd/hue-cli completion bash > completions/hue-cli.bash
	go run ./cmd/hue-cli completion zsh > completions/hue-cli.zsh
	go run ./cmd/hue-cli completion fish > completions/hue-cli.fish
	go run ./cmd/hue-cli completion powershell > completions/hue-cli.ps1

lint:
	@test -z "$$(gofmt -l .)" || (echo "Run gofmt -w ."; exit 1)
	go vet ./...

test:
	go test -race ./...
