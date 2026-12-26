build: build-release

build-dev:
	mkdir -p bin
	go build -trimpath -ldflags="-X main.buildMode=development" -o bin/smon-dev ./cmd/smon

build-release:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.buildMode=release" -o bin/smon ./cmd/smon

test:
	go test ./...

vet:
	go vet ./...
