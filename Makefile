LDFLAGS := -s -w

.PHONY: build linux test clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson ./cmd/crimson

linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson-linux-amd64 ./cmd/crimson

test:
	go vet ./...
	go test ./...

clean:
	rm -rf dist
