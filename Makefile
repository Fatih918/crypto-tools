.PHONY: test test-race vet run fmt

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

run:
	go run ./apps/api

fmt:
	gofmt -w apps internal
