.PHONY: build test run clean fmt vet coverage

BINARY=spheres

build:
	go build -o $(BINARY) .

build-linux:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/spheres-linux-amd64 .

build-windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o dist/spheres-windows-amd64.exe .

build-macos:
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o dist/spheres-darwin-arm64 .

test:
	go test -v -cover -coverprofile=coverage.out . 

coverage: test
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report written to coverage.html"

run: build
	./$(BINARY)

run-launcher:
	./spheres.sh

fmt:
	go fmt ./...

vet:
	go vet ./...

clean:
	rm -f $(BINARY) coverage.out coverage.html
	rm -rf /tmp/seven-spheres-*

# Stage 1 helper: show current test coverage percentage
cover-pct:
	@go test -cover . 2>&1 | grep -o '[0-9.]*%' || echo "Run 'make test' first"
