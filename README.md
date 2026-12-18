# deploystackr-plugin-example

A lightweight **Repo Inspector** WebAssembly plugin for [DeployStackr](https://github.com/eliotstocker/deploystackr), written in Go (`GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`) against the minimal 5-function `deploystackr_v1` ABI.

## What It Demonstrates

- **Schema-generated Go types** (`pluginapi/types.gen.go`): generated via `make generate` (`go-jsonschema`) directly from DeployStackr's [`manifest.schema.json`](../deploystackr/schemas/plugin/v1/manifest.schema.json) and [`protocol.schema.json`](../deploystackr/schemas/plugin/v1/protocol.schema.json) with zero runtime dependencies in `go.mod`.
- **Zero-SDK `deploystackr_v1` ABI** (`abi_wasm.go`) exporting `ds_alloc`, `ds_dealloc`, and `ds_call`, importing `host_call` and `host_read_response`.
- **Read-only Git context inspection** (`git.list_tree` + `git.read_file`) across real GitHub repositories at release tags (`eliotstocker/deploystackr` and `eliotstocker/VibeStackR`), detecting language stack, file counts, dependency counts (`go.mod` / `package.json`), and `README.md` / `SECURITY.md`.
- **Host-backed in-memory caching** (`cache.get`, `cache.set`, `cache.delete`) for repository trees, files (including negative lookups), and reports across Wasm runs, with explicit `HEAD` invalidation on manual rescans.
- **Live SSE progress & streaming enrichments** via `event.emit`.
- **Declarative UI slots & views**:
  - `overview.table.column` (`Stack`)
  - `service.header.action` (`Inspect Repo`), `service.meta.pill`, `service.section` (`Repository Snapshot`)
  - `environment.card.badge` & `environment.card.menu` (`Repo Inspector Report` modal)
  - `releases.table.column` (`Repo` pill with conditional rules + semi-custom `style`)
  - `releases.row.menu` (`Repo Report` modal & `Inspect Files` inline drawer)
  - `diff.panel` (`Repo Inspector Diff Summary`)
- **Opt-in MCP actions:** `plugin_repo-inspector_inspect_service`, `plugin_repo-inspector_inspect_version`, and `plugin_repo-inspector_language_stats` (returns per-language & per-extension file/byte breakdowns and largest files).

---

## Local Development with `vibestackr`

With `../deploystackr` checked out alongside this directory:

```sh
npx vibestackr
```

`vibestackr` automatically:
1. Seeds a safe local GitOps target repository at `.dev-tmp/gitops` (promotions stay local and never push to real remotes).
2. Compiles `dist/repo-inspector.wasm` using standard Go 1.24+ (`GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared`).
3. Builds the local DeployStackr binary from `../deploystackr` into `.dev-tmp/deploystackr`.
4. Runs `deploystackr -validate-plugin ./dist/repo-inspector.wasm` in the zero-capability `wazero` sandbox.
5. Starts DeployStackr at **http://localhost:8080** using your `gh auth token` (or `GITHUB_TOKEN`) and mounts `./dist`.

### Keyboard Shortcuts in `vibestackr`
- **`b`** — Rebuild `repo-inspector.wasm`, validate, and restart `deploystackr`
- **`v`** — Validate Wasm manifest via `-validate-plugin`
- **`t`** — Run Go unit tests (`CGO_ENABLED=0 go test -v ./...`)
- **`p`** — Query `http://localhost:8080/api/plugins`

---

## Installing in Kubernetes (Helm `values.yaml`)

```yaml
plugins:
  enabled: true
  installed:
    repo-inspector:
      version: "v0.1.0"
      url: "https://github.com/eliotstocker/deploystackr-plugin-example/releases/download/{{ .version }}/repo-inspector.wasm"
```

And grant optional overrides / `http_egress` / plugin `config` directly inside `values.yaml` if needed — read-only capabilities (`git_read`, `upstream_read`, `mcp_tools`) are auto-granted from the plugin manifest with zero `config.yaml` boilerplate:

```yaml
# Optional: narrow auto-granted capabilities or add plugin config inline in values.yaml
plugins:
  enabled: true
  installed:
    repo-inspector:
      version: "v0.1.0"
      url: "https://github.com/eliotstocker/deploystackr-plugin-example/releases/download/{{ .version }}/repo-inspector.wasm"
      # capabilities:
      #   git_read:
      #     repos: ["context"]
      #   mcp_tools: true
```
