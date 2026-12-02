.PHONY: test test-race test-python vet run migrate fmt

test:
	go test ./...

test-race:
	go test -race ./...

test-python:
	cd workers/python && PYTHONPATH=src python -m unittest discover -s tests -v

vet:
	go vet ./...

run:
	go run ./apps/api

migrate:
	go run ./apps/migrate

fmt:
	gofmt -w apps internal
