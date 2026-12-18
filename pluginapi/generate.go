package pluginapi

//go:generate go run github.com/atombender/go-jsonschema@v0.24.1 --only-models --tags json --minimal-names --disable-custom-types-for-maps --capitalization ID --capitalization UI --capitalization MCP --capitalization HTTP --capitalization ABI --schema-root-type https://deploystac.kr/schemas/plugin/v1/manifest.schema.json=Manifest --schema-root-type https://deploystac.kr/schemas/plugin/v1/protocol.schema.json=Protocol -p pluginapi -o types.gen.go ../../deploystackr/schemas/plugin/v1/manifest.schema.json ../../deploystackr/schemas/plugin/v1/protocol.schema.json
