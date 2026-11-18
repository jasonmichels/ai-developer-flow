.PHONY: build test run doctor demo
build:
	go build -o bin/engineer ./cmd/engineer
test:
	go test -race ./...
run:
	go run ./cmd/engineer serve
doctor:
	go run ./cmd/engineer doctor
demo:
	go run ./cmd/engineer demo
