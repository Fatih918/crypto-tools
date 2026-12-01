.PHONY: test test-race vet run migrate fmt

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

run:
	go run ./apps/api

migrate:
	go run ./apps/migrate

fmt:
	gofmt -w apps internal
