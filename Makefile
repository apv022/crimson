VERSION ?= 0.3.0
LDFLAGS := -s -w -X github.com/apv022/crimson.Version=$(VERSION)

PACKS ?= dist/packs

.PHONY: build headless desktop sol-app packs dist test clean

build: headless

# One static binary for servers, the CLI and the Sol app: no GUI libraries.
headless:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson ./cmd/crimson

# The same program with a native window (libgtk-3-dev, libwebkit2gtk-4.1-dev).
desktop:
	go build -tags desktop -trimpath -ldflags "$(LDFLAGS)" -o dist/crimson-desktop ./cmd/crimson

sol-app: headless
	./dist/crimson sol-install dist/sol-app

# The solver packs, from packaging/lock.json (docs/PACKS.md). Downloads about
# 2.5 GB the first time; give CRIMSON_PACKS_WORK to keep that elsewhere.
packs:
	python3 -I packaging/packs.py build $(PACKS)
	python3 -I packaging/packs.py notices $(PACKS) docs/PACKS-SBOM.md

# The complete package: both programs, the packs and the installer.
dist: headless desktop
	python3 -I packaging/dist.py $(VERSION) dist $(PACKS) dist

test:
	go vet ./...
	go test ./...

clean:
	rm -rf dist
