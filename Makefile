.PHONY: build check fmt vet lint test

build:
	go build -o bin/sy ./cmd/sy

check: fmt vet lint test

fmt:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

lint:
	go tool staticcheck ./...

test:
	go test -race ./...
