VERSION ?= 0.2.0-dev
LDFLAGS := -s -w -X github.com/apv022/crimson.Version=$(VERSION)

.PHONY: build headless desktop sol-app test clean

build: headless

# One static binary for servers, the CLI and the Sol app: no GUI libraries.
headless:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson ./cmd/crimson

# The same program with a native window (libgtk-3-dev, libwebkit2gtk-4.1-dev).
desktop:
	go build -tags desktop -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson-desktop ./cmd/crimson

sol-app: headless
	./dist/crimson sol-install dist/sol-app

test:
	go vet ./...
	go test ./...

clean:
	rm -rf dist
