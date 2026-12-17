package main

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

const pluginID = "repo-inspector"

var hostCallImpl func(req []byte) []byte

type abiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type guestRequest struct {
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

type guestResponse struct {
	OK     bool       `json:"ok"`
	Result any        `json:"result,omitempty"`
	Error  *abiError  `json:"error,omitempty"`
}

type hostRequest struct {
	Op     string `json:"op"`
	Params any    `json:"params,omitempty"`
}

type hostResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *abiError       `json:"error,omitempty"`
}

type treeEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

type fileSummary struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size string `json:"size"`
}

type repoReport struct {
	Ref          string        `json:"ref"`
	Stack        string        `json:"stack"`
	FileCount    int           `json:"file_count"`
	DepCount     int           `json:"dep_count"`
	HasReadme    bool          `json:"has_readme"`
	HasSecurity  bool          `json:"has_security"`
	SecurityText string        `json:"security_policy"`
	ReadmeText   string        `json:"readme_status"`
	Lockfiles    string        `json:"lockfiles"`
	TopFiles     []fileSummary `json:"top_files"`
}

func handleGuestCall(raw []byte) []byte {
	var req guestRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}

	switch req.Op {
	case "manifest":
		return marshalGuestOK(buildManifest())
	case "handshake":
		return marshalGuestOK(map[string]string{"abi_version": "v1"})
	case "init", "teardown":
		return marshalGuestOK(map[string]bool{"ok": true})
	case "enrich.service":
		return handleEnrichService(req.Params)
	case "enrich.versions":
		return handleEnrichVersions(req.Params)
	case "enrich.diff":
		return handleEnrichDiff(req.Params)
	case "action":
		return handleAction(req.Params)
	default:
		return marshalGuestErr("ERR_UNKNOWN_OP", fmt.Sprintf("unsupported op %q", req.Op))
	}
}

func buildManifest() map[string]any {
	return map[string]any{
		"api_version": "deploystackr.plugin/v1",
		"id":          pluginID,
		"name":        "Repo Inspector",
		"version":     "0.1.0",
		"description": "Inspects context repositories at release tags to surface stack, file counts, dependency counts, and policy files.",
		"capabilities": map[string]any{
			"git_read": map[string]any{
				"repos":          []string{"context", "gitops"},
				"max_file_bytes": 1048576,
			},
			"mcp_tools": true,
		},
		"limits": map[string]any{
			"max_memory_mb":   64,
			"timeout_seconds": 30,
			"max_concurrency": 2,
		},
		"hooks": []map[string]any{
			{"event": "service.indexed"},
			{"event": "versions.loaded"},
			{"event": "diff.computed"},
		},
		"actions": []map[string]any{
			{
				"id":                  "inspect_service",
				"title":               "Inspect Service Repository",
				"description":         "Inspect the service context repository at HEAD and refresh repository metadata.",
				"scope":               "service",
				"required_permission": "read",
				"expose_mcp":          true,
			},
			{
				"id":                  "inspect_version",
				"title":               "Inspect Release Version",
				"description":         "Inspect repository files and dependencies at a specific release tag or ref.",
				"scope":               "version",
				"required_permission": "read",
				"expose_mcp":          true,
			},
		},
		"ui": map[string]any{
			"views": map[string]any{
				"version-report": map[string]any{
					"presentation": "modal",
					"title":        "Repo Inspector — {{service}} {{version}}",
					"load_action":  "inspect_version",
					"blocks": []map[string]any{
						{
							"kind": "stat_grid",
							"items": []map[string]any{
								{"label": "Stack", "bind": "/stack", "tone": "info"},
								{"label": "Files", "bind": "/file_count"},
								{"label": "Dependencies", "bind": "/dep_count"},
								{"label": "Security Policy", "bind": "/security_policy"},
							},
						},
						{
							"kind": "kv_list",
							"items": []map[string]any{
								{"label": "Inspected Ref", "bind": "/ref"},
								{"label": "Manifests / Lockfiles", "bind": "/lockfiles"},
								{"label": "Documentation", "bind": "/readme_status"},
							},
						},
						{
							"kind": "heading",
							"title": "Sample Repository Files",
						},
						{
							"kind": "table",
							"bind": "/top_files",
							"columns": []map[string]any{
								{"header": "Path", "bind": "/path"},
								{"header": "Type", "bind": "/type", "render": "badge", "align": "center", "width": "90px"},
								{"header": "Size", "bind": "/size", "align": "right", "width": "100px"},
							},
						},
					},
				},
				"version-files-drawer": map[string]any{
					"presentation": "drawer",
					"title":        "Repository Files — {{version}}",
					"load_action":  "inspect_version",
					"blocks": []map[string]any{
						{
							"kind": "stat_grid",
							"items": []map[string]any{
								{"label": "Files", "bind": "/file_count"},
								{"label": "Dependencies", "bind": "/dep_count"},
								{"label": "Stack", "bind": "/stack"},
							},
						},
						{
							"kind": "table",
							"bind": "/top_files",
							"columns": []map[string]any{
								{"header": "Path", "bind": "/path"},
								{"header": "Size", "bind": "/size", "align": "right", "width": "96px"},
							},
						},
					},
				},
			},
			"slots": []map[string]any{
				{
					"id":     "stack-col",
					"slot":   "overview.table.column",
					"header": "Stack",
					"width":  "110px",
					"align":  "center",
					"bind":   "/stack",
					"empty":  "—",
					"render": "badge",
					"tone":   "info",
				},
				{
					"id":    "inspect-btn",
					"slot":  "service.header.action",
					"label": "Inspect Repo",
					"icon":  "package",
					"on_click": map[string]any{
						"invoke_action": "inspect_service",
					},
				},
				{
					"id":     "stack-pill",
					"slot":   "service.meta.pill",
					"label":  "Stack",
					"bind":   "/stack",
					"render": "badge",
					"tone":   "info",
				},
				{
					"id":       "repo-snapshot",
					"slot":     "service.section",
					"title":    "Repository Snapshot",
					"position": "after_environments",
					"blocks": []map[string]any{
						{
							"kind": "stat_grid",
							"items": []map[string]any{
								{"label": "Primary Stack", "bind": "/stack", "tone": "info"},
								{"label": "Tracked Files", "bind": "/file_count"},
								{"label": "Dependencies", "bind": "/dep_count"},
								{"label": "SECURITY.md", "bind": "/security_policy"},
							},
						},
						{
							"kind": "kv_list",
							"items": []map[string]any{
								{"label": "Inspected Ref", "bind": "/ref"},
								{"label": "Manifests", "bind": "/lockfiles"},
								{"label": "README", "bind": "/readme_status"},
							},
						},
						{
							"kind": "action_bar",
							"actions": []map[string]any{
								{
									"label": "Re-scan Repository",
									"tone":  "info",
									"on_click": map[string]any{
										"invoke_action": "inspect_service",
									},
								},
							},
						},
					},
				},
				{
					"id":       "env-files-badge",
					"slot":     "environment.card.badge",
					"template": "{{/file_count}} files",
					"empty":    "",
					"render":   "badge",
					"tone":     "info",
					"rules": []map[string]any{
						{
							"when": map[string]any{"ptr": "/has_security", "eq": true},
							"tone": "success",
							"style": map[string]string{
								"letterSpacing": "0.01em",
							},
						},
					},
					"on_click": map[string]any{
						"open_view": "version-report",
					},
				},
				{
					"id":    "env-menu-report",
					"slot":  "environment.card.menu",
					"label": "Repo Inspector Report",
					"icon":  "package",
					"on_click": map[string]any{
						"open_view": "version-report",
					},
				},
				{
					"id":       "ver-stats-col",
					"slot":     "releases.table.column",
					"header":   "Repo",
					"align":    "center",
					"width":    "115px",
					"template": "{{/file_count}}f · {{/dep_count}}d",
					"empty":    "—",
					"render":   "badge",
					"tone":     "neutral",
					"rules": []map[string]any{
						{
							"when": map[string]any{"ptr": "/has_security", "eq": true},
							"tone": "success",
							"style": map[string]string{
								"fontWeight": "700",
							},
						},
					},
					"on_click": map[string]any{
						"open_view": "version-report",
					},
				},
				{
					"id":    "row-menu-modal",
					"slot":  "releases.row.menu",
					"label": "Repo Report",
					"icon":  "package",
					"on_click": map[string]any{
						"open_view": "version-report",
					},
				},
				{
					"id":    "row-menu-drawer",
					"slot":  "releases.row.menu",
					"label": "Inspect Files",
					"icon":  "activity",
					"on_click": map[string]any{
						"open_view": "version-files-drawer",
					},
				},
				{
					"id":    "diff-summary",
					"slot":  "diff.panel",
					"title": "Repo Inspector Diff Summary",
					"blocks": []map[string]any{
						{
							"kind": "kv_list",
							"items": []map[string]any{
								{"label": "Commits Included", "bind": "/commit_count"},
								{"label": "Referenced PRs", "bind": "/pr_count"},
								{"label": "Unique Authors", "bind": "/author_count"},
								{"label": "Direction", "bind": "/direction", "render": "badge"},
							},
						},
					},
				},
			},
		},
	}
}

func handleEnrichService(raw json.RawMessage) []byte {
	var p struct {
		Service struct {
			Service      string         `json:"service"`
			Environments map[string]any `json:"environments"`
		} `json:"service"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}
	svc := p.Service.Service
	if svc == "" {
		return marshalGuestErr("ERR_BAD_REQUEST", "missing service name")
	}

	emitEvent("progress", "service", svc, "", "", map[string]any{
		"percent": 20,
		"message": "Inspecting context repository at HEAD...",
	})

	report, err := inspectContextRepo(svc, "HEAD")
	if err != nil {
		return marshalGuestErr("ERR_GIT", err.Error())
	}

	envsOut := make(map[string]any, len(p.Service.Environments))
	for envName := range p.Service.Environments {
		envsOut[envName] = report
	}

	return marshalGuestOK(map[string]any{
		"service":      report,
		"environments": envsOut,
	})
}

func handleEnrichVersions(raw json.RawMessage) []byte {
	var p struct {
		Service struct {
			Service string `json:"service"`
		} `json:"service"`
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}
	svc := p.Service.Service
	if svc == "" {
		return marshalGuestErr("ERR_BAD_REQUEST", "missing service name")
	}

	limit := len(p.Versions)
	if limit > 6 {
		limit = 6
	}

	results := make(map[string]any, limit)
	for i := 0; i < limit; i++ {
		ver := p.Versions[i].Version
		if ver == "" {
			continue
		}
		pct := ((i + 1) * 100) / limit
		emitEvent("progress", "service", svc, "", "", map[string]any{
			"percent": pct,
			"message": fmt.Sprintf("Inspecting %s (%d/%d)...", ver, i+1, limit),
		})

		report, err := inspectContextRepo(svc, ver)
		if err != nil {
			continue
		}
		results[ver] = report
		emitEvent("enrichment", "version", svc, "", ver, report)
	}

	return marshalGuestOK(map[string]any{
		"versions": results,
	})
}

func handleEnrichDiff(raw json.RawMessage) []byte {
	var p struct {
		Service string `json:"service"`
		Diff    struct {
			FromVersion string `json:"from_version"`
			ToVersion   string `json:"to_version"`
			IsRollback  bool   `json:"is_rollback"`
			Commits     []struct {
				AuthorEmail string `json:"author_email"`
				PRNumber    int    `json:"pr_number"`
			} `json:"commits"`
		} `json:"diff"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}

	authors := make(map[string]bool)
	prs := make(map[int]bool)
	for _, c := range p.Diff.Commits {
		if c.AuthorEmail != "" {
			authors[c.AuthorEmail] = true
		}
		if c.PRNumber > 0 {
			prs[c.PRNumber] = true
		}
	}
	direction := "Forward Upgrade"
	if p.Diff.IsRollback {
		direction = "Rollback"
	}

	return marshalGuestOK(map[string]any{
		"data": map[string]any{
			"commit_count": len(p.Diff.Commits),
			"pr_count":     len(prs),
			"author_count": len(authors),
			"direction":    direction,
		},
	})
}

func handleAction(raw json.RawMessage) []byte {
	var p struct {
		Action      string `json:"action"`
		Service     string `json:"service"`
		Environment string `json:"environment"`
		Version     string `json:"version"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}
	if p.Service == "" {
		return marshalGuestErr("ERR_BAD_REQUEST", "service is required")
	}

	ref := p.Version
	if ref == "" || ref == "unknown" {
		ref = "HEAD"
	}

	emitEvent("progress", "service", p.Service, p.Environment, p.Version, map[string]any{
		"percent": 30,
		"message": fmt.Sprintf("Scanning %s at %s...", p.Service, ref),
	})

	report, err := inspectContextRepo(p.Service, ref)
	if err != nil {
		return marshalGuestErr("ERR_GIT", err.Error())
	}

	entityKind := "service"
	entityKey := p.Service
	if p.Action == "inspect_version" && p.Version != "" && p.Version != "unknown" {
		if p.Environment != "" {
			entityKind = "environment"
			entityKey = p.Service + "/" + p.Environment
		} else {
			entityKind = "version"
			entityKey = p.Service + "@" + p.Version
		}
	}

	return marshalGuestOK(map[string]any{
		"result": report,
		"enrichment": map[string]any{
			"entity_kind": entityKind,
			"entity_key":  entityKey,
			"data":        report,
		},
	})
}

func inspectContextRepo(service, ref string) (*repoReport, error) {
	treeResp, err := callHost("git.list_tree", map[string]any{
		"scope":       "context",
		"service":     service,
		"ref":         ref,
		"max_entries": 2000,
	})
	if err != nil {
		return nil, err
	}
	var treeData struct {
		Ref     string      `json:"ref"`
		Entries []treeEntry `json:"entries"`
	}
	if err := json.Unmarshal(treeResp, &treeData); err != nil {
		return nil, err
	}

	hasGoMod := false
	hasPkgJSON := false
	hasCargo := false
	hasPy := false
	hasReadme := false
	hasSecurity := false
	var lockfiles []string
	var files []treeEntry

	for _, e := range treeData.Entries {
		if e.Type != "blob" {
			continue
		}
		files = append(files, e)
		base := strings.ToLower(path.Base(e.Path))
		switch base {
		case "go.mod":
			hasGoMod = true
			if e.Path == "go.mod" {
				lockfiles = append(lockfiles, e.Path)
			}
		case "package.json":
			hasPkgJSON = true
			if e.Path == "package.json" || e.Path == "web/package.json" {
				lockfiles = append(lockfiles, e.Path)
			}
		case "cargo.toml":
			hasCargo = true
			if e.Path == "Cargo.toml" {
				lockfiles = append(lockfiles, e.Path)
			}
		case "pyproject.toml", "requirements.txt":
			hasPy = true
			lockfiles = append(lockfiles, e.Path)
		case "readme.md":
			hasReadme = true
		case "security.md":
			hasSecurity = true
		}
	}

	stack := detectStack(hasGoMod, hasPkgJSON, hasCargo, hasPy)
	depCount := 0
	if hasGoMod {
		if raw, ok := readContextFile(service, treeData.Ref, "go.mod"); ok {
			depCount += countGoModDeps(raw)
		}
	}
	if hasPkgJSON {
		if raw, ok := readContextFile(service, treeData.Ref, "package.json"); ok {
			depCount += countPackageJSONDeps(raw)
		} else if raw, ok := readContextFile(service, treeData.Ref, "web/package.json"); ok {
			depCount += countPackageJSONDeps(raw)
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Size > files[j].Size
	})
	topLimit := len(files)
	if topLimit > 15 {
		topLimit = 15
	}
	topFiles := make([]fileSummary, 0, topLimit)
	for i := 0; i < topLimit; i++ {
		topFiles = append(topFiles, fileSummary{
			Path: files[i].Path,
			Type: strings.TrimPrefix(path.Ext(files[i].Path), "."),
			Size: formatBytes(files[i].Size),
		})
	}

	secText := "Missing"
	if hasSecurity {
		secText = "Present"
	}
	readmeText := "No README.md"
	if hasReadme {
		readmeText = "README.md present"
	}
	lockText := "None detected"
	if len(lockfiles) > 0 {
		sort.Strings(lockfiles)
		lockText = strings.Join(lockfiles, ", ")
	}

	return &repoReport{
		Ref:          treeData.Ref,
		Stack:        stack,
		FileCount:    len(files),
		DepCount:     depCount,
		HasReadme:    hasReadme,
		HasSecurity:  hasSecurity,
		SecurityText: secText,
		ReadmeText:   readmeText,
		Lockfiles:    lockText,
		TopFiles:     topFiles,
	}, nil
}

func readContextFile(service, ref, filePath string) (string, bool) {
	raw, err := callHost("git.read_file", map[string]any{
		"scope":   "context",
		"service": service,
		"ref":     ref,
		"path":    filePath,
	})
	if err != nil {
		return "", false
	}
	var res struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Encoding != "utf8" {
		return "", false
	}
	return res.Content, true
}

func detectStack(hasGo, hasNode, hasRust, hasPy bool) string {
	var found []string
	if hasGo {
		found = append(found, "Go")
	}
	if hasNode {
		found = append(found, "Node.js")
	}
	if hasRust {
		found = append(found, "Rust")
	}
	if hasPy {
		found = append(found, "Python")
	}
	if len(found) == 0 {
		return "Unknown"
	}
	if len(found) == 1 {
		return found[0]
	}
	return strings.Join(found, " + ")
}

func countGoModDeps(content string) int {
	count := 0
	inBlock := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inBlock = true
			continue
		}
		if inBlock {
			if line == ")" {
				inBlock = false
				continue
			}
			if !strings.Contains(line, "// indirect") {
				count++
			}
			continue
		}
		if strings.HasPrefix(line, "require ") && !strings.Contains(line, "// indirect") {
			count++
		}
	}
	return count
}

func countPackageJSONDeps(content string) int {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal([]byte(content), &pkg); err != nil {
		return 0
	}
	return len(pkg.Dependencies) + len(pkg.DevDependencies)
}

func formatBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
}

func callHost(op string, params any) (json.RawMessage, error) {
	if hostCallImpl == nil {
		return nil, fmt.Errorf("host_call not initialized")
	}
	reqBytes, err := json.Marshal(hostRequest{Op: op, Params: params})
	if err != nil {
		return nil, err
	}
	respBytes := hostCallImpl(reqBytes)
	var resp hostResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return nil, err
	}
	if !resp.OK {
		if resp.Error != nil {
			return nil, fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
		}
		return nil, fmt.Errorf("host call %q failed", op)
	}
	return resp.Result, nil
}

func emitEvent(kind, targetKind, service, env, version string, payload any) {
	_, _ = callHost("event.emit", map[string]any{
		"kind": kind,
		"target": map[string]any{
			"kind":        targetKind,
			"service":     service,
			"environment": env,
			"version":     version,
		},
		"payload": payload,
	})
}

func marshalGuestOK(v any) []byte {
	b, err := json.Marshal(guestResponse{OK: true, Result: v})
	if err != nil {
		return marshalGuestErr("ERR_INTERNAL", err.Error())
	}
	return b
}

func marshalGuestErr(code, msg string) []byte {
	b, _ := json.Marshal(guestResponse{
		OK:    false,
		Error: &abiError{Code: code, Message: msg},
	})
	return b
}
