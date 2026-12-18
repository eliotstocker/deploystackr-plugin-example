DEPLOYSTACKR_BIN ?= .dev-tmp/deploystackr
SCHEMA_DIR ?= ../deploystackr/schemas/plugin/v1
GO_JSONSCHEMA_VERSION ?= v0.24.1

.PHONY: generate build test validate clean

generate:
	@mkdir -p pluginapi
	go run github.com/atombender/go-jsonschema@$(GO_JSONSCHEMA_VERSION) \
		--only-models --tags json --minimal-names --disable-custom-types-for-maps \
		--capitalization ID --capitalization UI --capitalization MCP --capitalization HTTP --capitalization ABI \
		--schema-root-type https://deploystac.kr/schemas/plugin/v1/manifest.schema.json=Manifest \
		--schema-root-type https://deploystac.kr/schemas/plugin/v1/protocol.schema.json=Protocol \
		-p pluginapi \
		-o pluginapi/types.gen.go \
		"$(SCHEMA_DIR)/manifest.schema.json" \
		"$(SCHEMA_DIR)/protocol.schema.json"

build:
	@mkdir -p dist
	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o dist/repo-inspector.wasm .

test:
	CGO_ENABLED=0 go test -v ./...

validate:
	$(DEPLOYSTACKR_BIN) -validate-plugin dist/repo-inspector.wasm

clean:
	rm -rf dist .dev-tmp
