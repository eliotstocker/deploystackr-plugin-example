DEPLOYSTACKR_BIN ?= .dev-tmp/deploystackr

.PHONY: build test validate clean

build:
	@mkdir -p dist
	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o dist/repo-inspector.wasm .

test:
	CGO_ENABLED=0 go test -v ./...

validate:
	$(DEPLOYSTACKR_BIN) -validate-plugin dist/repo-inspector.wasm

clean:
	rm -rf dist .dev-tmp
