package main

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/eliotstocker/deploystackr-plugin-example/pluginapi"
)

const (
	pluginID             = "repo-inspector"
	immutableRefCacheTTL = 3600
	headRefCacheTTL      = 60
	maxCachedFileBytes   = 200 * 1024
)

var hostCallImpl func(req []byte) []byte

func refCacheTTL(ref string) int {
	if ref == "" || ref == "HEAD" {
		return headRefCacheTTL
	}
	return immutableRefCacheTTL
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

type languageStat struct {
	Language string  `json:"language"`
	Files    int     `json:"files"`
	Bytes    int64   `json:"bytes"`
	Size     string  `json:"size"`
	Percent  float64 `json:"percent"`
}

type extensionStat struct {
	Extension string `json:"extension"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
	Size      string `json:"size"`
}

type languageStatsReport struct {
	Service      string          `json:"service"`
	Ref          string          `json:"ref"`
	PathPrefix   string          `json:"path_prefix,omitempty"`
	TotalFiles   int             `json:"total_files"`
	TotalBytes   int64           `json:"total_bytes"`
	TotalSize    string          `json:"total_size"`
	Languages    []languageStat  `json:"languages"`
	Extensions   []extensionStat `json:"extensions"`
	LargestFiles []fileSummary   `json:"largest_files"`
}

func ptr[T any](v T) *T {
	return &v
}

func decodeAny(src any, dst any) error {
	if src == nil {
		return nil
	}
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func handleGuestCall(raw []byte) []byte {
	var req pluginapi.GuestRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}

	switch req.Op {
	case pluginapi.OpManifest:
		return marshalGuestOK(buildManifest())
	case pluginapi.OpHandshake:
		return marshalGuestOK(map[string]string{"abi_version": "v1"})
	case pluginapi.OpInit, pluginapi.OpTeardown:
		return marshalGuestOK(map[string]bool{"ok": true})
	case pluginapi.OpEnrichService:
		return handleEnrichService(req.Params)
	case pluginapi.OpEnrichVersions:
		return handleEnrichVersions(req.Params)
	case pluginapi.OpEnrichDiff:
		return handleEnrichDiff(req.Params)
	case pluginapi.OpAction:
		return handleAction(req.Params)
	default:
		return marshalGuestErr("ERR_UNKNOWN_OP", fmt.Sprintf("unsupported op %q", req.Op))
	}
}

func buildManifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		ApiVersion:  "deploystackr.plugin/v1",
		ID:          pluginID,
		Name:        "Repo Inspector",
		Version:     "0.1.0",
		Description: ptr("Inspects context repositories at release tags to surface stack, file counts, dependency counts, and policy files."),
		Capabilities: &pluginapi.Capabilities{
			GitRead: &pluginapi.GitRead{
				Repos:        []pluginapi.Repo{pluginapi.RepoContext, pluginapi.RepoGitops},
				MaxFileBytes: ptr(1048576),
			},
			MCPTools: ptr(true),
		},
		Limits: &pluginapi.Limits{
			MaxMemoryMb:    ptr(64),
			TimeoutSeconds: ptr(30),
			MaxConcurrency: ptr(2),
		},
		Hooks: []pluginapi.Hook{
			{Event: pluginapi.EventServiceIndexed},
			{Event: pluginapi.EventVersionsLoaded},
			{Event: pluginapi.EventDiffComputed},
		},
		Actions: []pluginapi.ActionsAction{
			{
				ID:                 "inspect_service",
				Title:              "Inspect Service Repository",
				Description:        ptr("Inspect the service context repository at HEAD and refresh repository metadata."),
				Scope:              ptr(pluginapi.ScopeService),
				RequiredPermission: ptr(pluginapi.RequiredPermissionRead),
				ExposeMCP:          ptr(true),
			},
			{
				ID:                 "inspect_version",
				Title:              "Inspect Release Version",
				Description:        ptr("Inspect repository files and dependencies at a specific release tag or ref."),
				Scope:              ptr(pluginapi.ScopeVersion),
				RequiredPermission: ptr(pluginapi.RequiredPermissionRead),
				ExposeMCP:          ptr(true),
			},
			{
				ID:                 "language_stats",
				Title:              "Repository Language & File Stats",
				Description:        ptr("Return per-language and per-extension file counts, byte totals, percentages, and largest files for a service repository at HEAD or a specific release tag."),
				Scope:              ptr(pluginapi.ScopeService),
				RequiredPermission: ptr(pluginapi.RequiredPermissionRead),
				ExposeMCP:          ptr(true),
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"version": map[string]any{
							"type":        "string",
							"description": "Optional release tag or commit ref to inspect (defaults to HEAD).",
						},
						"path_prefix": map[string]any{
							"type":        "string",
							"description": "Optional repository path prefix filter (e.g. 'pkg/' or 'web/').",
						},
						"top_n": map[string]any{
							"type":        "integer",
							"description": "Number of largest files to include (1-50, default 10).",
							"minimum":     1,
							"maximum":     50,
						},
					},
				},
			},
		},
		UI: &pluginapi.UI{
			Views: map[string]pluginapi.UIView{
				"version-report": {
					Presentation: pluginapi.PresentationModal,
					Title:        "Repo Inspector — {{service}} {{version}}",
					LoadAction:   ptr("inspect_version"),
					Blocks: []pluginapi.UIBlock{
						{
							Kind: pluginapi.KindStatGrid,
							Items: []pluginapi.UIBlockItem{
								{Label: "Stack", Bind: ptr("/stack"), Tone: ptr("info")},
								{Label: "Files", Bind: ptr("/file_count")},
								{Label: "Dependencies", Bind: ptr("/dep_count")},
								{Label: "Security Policy", Bind: ptr("/security_policy")},
							},
						},
						{
							Kind: pluginapi.KindKvList,
							Items: []pluginapi.UIBlockItem{
								{Label: "Inspected Ref", Bind: ptr("/ref")},
								{Label: "Manifests / Lockfiles", Bind: ptr("/lockfiles")},
								{Label: "Documentation", Bind: ptr("/readme_status")},
							},
						},
						{
							Kind:  pluginapi.KindHeading,
							Title: ptr("Sample Repository Files"),
						},
						{
							Kind: pluginapi.KindTable,
							Bind: ptr("/top_files"),
							Columns: []pluginapi.UITableColumn{
								{Header: "Path", Bind: ptr("/path")},
								{Header: "Type", Bind: ptr("/type"), Render: ptr(pluginapi.RenderBadge), Align: ptr(pluginapi.AlignCenter), Width: ptr("90px")},
								{Header: "Size", Bind: ptr("/size"), Align: ptr(pluginapi.AlignRight), Width: ptr("100px")},
							},
						},
					},
				},
				"version-files-drawer": {
					Presentation: pluginapi.PresentationDrawer,
					Title:        "Repository Files — {{version}}",
					LoadAction:   ptr("inspect_version"),
					Blocks: []pluginapi.UIBlock{
						{
							Kind: pluginapi.KindStatGrid,
							Items: []pluginapi.UIBlockItem{
								{Label: "Files", Bind: ptr("/file_count")},
								{Label: "Dependencies", Bind: ptr("/dep_count")},
								{Label: "Stack", Bind: ptr("/stack")},
							},
						},
						{
							Kind: pluginapi.KindTable,
							Bind: ptr("/top_files"),
							Columns: []pluginapi.UITableColumn{
								{Header: "Path", Bind: ptr("/path")},
								{Header: "Size", Bind: ptr("/size"), Align: ptr(pluginapi.AlignRight), Width: ptr("96px")},
							},
						},
					},
				},
			},
			Slots: []pluginapi.UISlot{
				{
					ID:     "stack-col",
					Slot:   pluginapi.SlotOverviewTableColumn,
					Header: ptr("Stack"),
					Width:  ptr("110px"),
					Align:  ptr(pluginapi.UISlotAlignCenter),
					Bind:   ptr("/stack"),
					Empty:  ptr("—"),
					Render: ptr(pluginapi.UISlotRenderBadge),
					Tone:   ptr("info"),
				},
				{
					ID:    "inspect-btn",
					Slot:  pluginapi.SlotServiceHeaderAction,
					Label: ptr("Inspect Repo"),
					Icon:  ptr("package"),
					OnClick: &pluginapi.UIActionTrigger{
						InvokeAction: ptr("inspect_service"),
					},
				},
				{
					ID:     "stack-pill",
					Slot:   pluginapi.SlotServiceMetaPill,
					Label:  ptr("Stack"),
					Bind:   ptr("/stack"),
					Render: ptr(pluginapi.UISlotRenderBadge),
					Tone:   ptr("info"),
				},
				{
					ID:       "repo-snapshot",
					Slot:     pluginapi.SlotServiceSection,
					Title:    ptr("Repository Snapshot"),
					Position: ptr(pluginapi.PositionAfterEnvironments),
					Blocks: []pluginapi.UIBlock{
						{
							Kind: pluginapi.KindStatGrid,
							Items: []pluginapi.UIBlockItem{
								{Label: "Primary Stack", Bind: ptr("/stack"), Tone: ptr("info")},
								{Label: "Tracked Files", Bind: ptr("/file_count")},
								{Label: "Dependencies", Bind: ptr("/dep_count")},
								{Label: "SECURITY.md", Bind: ptr("/security_policy")},
							},
						},
						{
							Kind: pluginapi.KindKvList,
							Items: []pluginapi.UIBlockItem{
								{Label: "Inspected Ref", Bind: ptr("/ref")},
								{Label: "Manifests", Bind: ptr("/lockfiles")},
								{Label: "README", Bind: ptr("/readme_status")},
							},
						},
						{
							Kind: pluginapi.KindActionBar,
							Actions: []pluginapi.Action{
								{
									Label: "Re-scan Repository",
									Tone:  ptr("info"),
									OnClick: &pluginapi.UIActionTrigger{
										InvokeAction: ptr("inspect_service"),
									},
								},
							},
						},
					},
				},
				{
					ID:       "env-files-badge",
					Slot:     pluginapi.SlotEnvironmentCardBadge,
					Template: ptr("{{/file_count}} files"),
					Empty:    ptr(""),
					Render:   ptr(pluginapi.UISlotRenderBadge),
					Tone:     ptr("info"),
					Rules: []pluginapi.UIRule{
						{
							When: pluginapi.UICondition{Ptr: "/has_security", Eq: true},
							Tone: ptr(pluginapi.ToneSuccess),
							Style: map[string]string{
								"letterSpacing": "0.01em",
							},
						},
					},
					OnClick: &pluginapi.UIActionTrigger{
						OpenView: ptr("version-report"),
					},
				},
				{
					ID:    "env-menu-report",
					Slot:  pluginapi.SlotEnvironmentCardMenu,
					Label: ptr("Repo Inspector Report"),
					Icon:  ptr("package"),
					OnClick: &pluginapi.UIActionTrigger{
						OpenView: ptr("version-report"),
					},
				},
				{
					ID:       "ver-stats-col",
					Slot:     pluginapi.SlotReleasesTableColumn,
					Header:   ptr("Repo"),
					Align:    ptr(pluginapi.UISlotAlignCenter),
					Width:    ptr("115px"),
					Template: ptr("{{/file_count}}f · {{/dep_count}}d"),
					Empty:    ptr("—"),
					Render:   ptr(pluginapi.UISlotRenderBadge),
					Tone:     ptr("neutral"),
					Rules: []pluginapi.UIRule{
						{
							When: pluginapi.UICondition{Ptr: "/has_security", Eq: true},
							Tone: ptr(pluginapi.ToneSuccess),
							Style: map[string]string{
								"fontWeight": "700",
							},
						},
					},
					OnClick: &pluginapi.UIActionTrigger{
						OpenView: ptr("version-report"),
					},
				},
				{
					ID:    "row-menu-modal",
					Slot:  pluginapi.SlotReleasesRowMenu,
					Label: ptr("Repo Report"),
					Icon:  ptr("package"),
					OnClick: &pluginapi.UIActionTrigger{
						OpenView: ptr("version-report"),
					},
				},
				{
					ID:    "row-menu-drawer",
					Slot:  pluginapi.SlotReleasesRowMenu,
					Label: ptr("Inspect Files"),
					Icon:  ptr("activity"),
					OnClick: &pluginapi.UIActionTrigger{
						OpenView: ptr("version-files-drawer"),
					},
				},
				{
					ID:    "diff-summary",
					Slot:  pluginapi.SlotDiffPanel,
					Title: ptr("Repo Inspector Diff Summary"),
					Blocks: []pluginapi.UIBlock{
						{
							Kind: pluginapi.KindKvList,
							Items: []pluginapi.UIBlockItem{
								{Label: "Commits Included", Bind: ptr("/commit_count")},
								{Label: "Referenced PRs", Bind: ptr("/pr_count")},
								{Label: "Unique Authors", Bind: ptr("/author_count")},
								{Label: "Direction", Bind: ptr("/direction"), Render: ptr(pluginapi.UIBlockItemRenderBadge)},
							},
						},
					},
				},
			},
		},
	}
}

func handleEnrichService(rawParams any) []byte {
	var p struct {
		Service struct {
			Service      string         `json:"service"`
			Environments map[string]any `json:"environments"`
		} `json:"service"`
	}
	if err := decodeAny(rawParams, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}
	svc := p.Service.Service
	if svc == "" {
		return marshalGuestErr("ERR_BAD_REQUEST", "missing service name")
	}

	emitEvent(pluginapi.EventEnvelopeKindProgress, pluginapi.TargetKindService, svc, "", "", map[string]any{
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

	return marshalGuestOK(pluginapi.EnrichServiceResult{
		Service:      report,
		Environments: envsOut,
	})
}

func handleEnrichVersions(rawParams any) []byte {
	var p struct {
		Service struct {
			Service string `json:"service"`
		} `json:"service"`
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	if err := decodeAny(rawParams, &p); err != nil {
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
		emitEvent(pluginapi.EventEnvelopeKindProgress, pluginapi.TargetKindService, svc, "", "", map[string]any{
			"percent": pct,
			"message": fmt.Sprintf("Inspecting %s (%d/%d)...", ver, i+1, limit),
		})

		report, err := inspectContextRepo(svc, ver)
		if err != nil {
			continue
		}
		results[ver] = report
		emitEvent(pluginapi.EventEnvelopeKindEnrichment, pluginapi.TargetKindVersion, svc, "", ver, report)
	}

	return marshalGuestOK(pluginapi.EnrichVersionsResult{
		Versions: results,
	})
}

func handleEnrichDiff(rawParams any) []byte {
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
	if err := decodeAny(rawParams, &p); err != nil {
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

	return marshalGuestOK(pluginapi.EnrichDiffResult{
		Data: map[string]any{
			"commit_count": len(p.Diff.Commits),
			"pr_count":     len(prs),
			"author_count": len(authors),
			"direction":    direction,
		},
	})
}

func handleAction(rawParams any) []byte {
	var p struct {
		Action      string          `json:"action"`
		Service     string          `json:"service"`
		Environment string          `json:"environment"`
		Version     string          `json:"version"`
		Input       json.RawMessage `json:"input,omitempty"`
	}
	if err := decodeAny(rawParams, &p); err != nil {
		return marshalGuestErr("ERR_BAD_REQUEST", err.Error())
	}
	if p.Service == "" {
		return marshalGuestErr("ERR_BAD_REQUEST", "service is required")
	}

	ref := p.Version
	if ref == "" || ref == "unknown" {
		ref = "HEAD"
	}

	if p.Action == "language_stats" {
		var input struct {
			Version    string `json:"version"`
			PathPrefix string `json:"path_prefix"`
			TopN       int    `json:"top_n"`
		}
		if len(p.Input) > 0 {
			_ = json.Unmarshal(p.Input, &input)
		}
		if ref == "HEAD" && strings.TrimSpace(input.Version) != "" && input.Version != "unknown" {
			ref = strings.TrimSpace(input.Version)
		}
		stats, err := computeLanguageStats(p.Service, ref, input.PathPrefix, input.TopN)
		if err != nil {
			return marshalGuestErr("ERR_GIT", err.Error())
		}
		return marshalGuestOK(pluginapi.ActionResult{
			Result: stats,
		})
	}

	if p.Action == "inspect_service" || ref == "HEAD" {
		cacheDelete("repo:" + p.Service + "@HEAD")
		cacheDelete("tree:" + p.Service + "@HEAD")
	}

	emitEvent(pluginapi.EventEnvelopeKindProgress, pluginapi.TargetKindService, p.Service, p.Environment, p.Version, map[string]any{
		"percent": 30,
		"message": fmt.Sprintf("Scanning %s at %s...", p.Service, ref),
	})

	report, err := inspectContextRepo(p.Service, ref)
	if err != nil {
		return marshalGuestErr("ERR_GIT", err.Error())
	}

	entityKind := pluginapi.EntityKindService
	entityKey := p.Service
	if p.Action == "inspect_version" && p.Version != "" && p.Version != "unknown" {
		if p.Environment != "" {
			entityKind = pluginapi.EntityKindEnvironment
			entityKey = p.Service + "/" + p.Environment
		} else {
			entityKind = pluginapi.EntityKindVersion
			entityKey = p.Service + "@" + p.Version
		}
	}

	return marshalGuestOK(pluginapi.ActionResult{
		Result: report,
		Enrichment: &pluginapi.Enrichment{
			EntityKind: entityKind,
			EntityKey:  entityKey,
			Data:       report,
		},
	})
}

type contextTreeData struct {
	Ref     string      `json:"ref"`
	Entries []treeEntry `json:"entries"`
}

type cachedFile struct {
	Found   bool   `json:"found"`
	Content string `json:"content,omitempty"`
}

func listContextTree(service, ref string) (*contextTreeData, error) {
	if ref == "" {
		ref = "HEAD"
	}
	cacheKey := "tree:" + service + "@" + ref
	var cached contextTreeData
	if cacheGet(cacheKey, &cached) {
		return &cached, nil
	}

	treeResp, err := callHost(pluginapi.HostRequestOpGitListTree, map[string]any{
		"scope":       "context",
		"service":     service,
		"ref":         ref,
		"max_entries": 2000,
	})
	if err != nil {
		return nil, err
	}
	var treeData contextTreeData
	if err := decodeAny(treeResp, &treeData); err != nil {
		return nil, err
	}
	cacheSet(cacheKey, &treeData, refCacheTTL(ref))
	if treeData.Ref != "" && treeData.Ref != ref {
		cacheSet("tree:"+service+"@"+treeData.Ref, &treeData, immutableRefCacheTTL)
	}
	return &treeData, nil
}

func computeLanguageStats(service, ref, pathPrefix string, topN int) (*languageStatsReport, error) {
	if ref == "" {
		ref = "HEAD"
	}
	if topN <= 0 {
		topN = 10
	}
	if topN > 50 {
		topN = 50
	}
	prefix := strings.TrimPrefix(strings.TrimSpace(pathPrefix), "/")

	cacheKey := "langstats:" + service + "@" + ref + ":" + prefix + ":" + strconv.Itoa(topN)
	var cached languageStatsReport
	if cacheGet(cacheKey, &cached) {
		return &cached, nil
	}

	treeData, err := listContextTree(service, ref)
	if err != nil {
		return nil, err
	}

	langTotals := make(map[string]*languageStat)
	extTotals := make(map[string]*extensionStat)
	var files []treeEntry
	var totalBytes int64

	for _, e := range treeData.Entries {
		if e.Type != "blob" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(e.Path, prefix) {
			continue
		}
		files = append(files, e)
		totalBytes += e.Size

		lang := detectLanguage(e.Path)
		ls, ok := langTotals[lang]
		if !ok {
			ls = &languageStat{Language: lang}
			langTotals[lang] = ls
		}
		ls.Files++
		ls.Bytes += e.Size

		ext := strings.ToLower(path.Ext(e.Path))
		if ext == "" {
			ext = "(none)"
		}
		es, ok := extTotals[ext]
		if !ok {
			es = &extensionStat{Extension: ext}
			extTotals[ext] = es
		}
		es.Files++
		es.Bytes += e.Size
	}

	langs := make([]languageStat, 0, len(langTotals))
	for _, ls := range langTotals {
		ls.Size = formatBytes(ls.Bytes)
		if totalBytes > 0 {
			ls.Percent = float64(int((float64(ls.Bytes)*1000/float64(totalBytes))+0.5)) / 10
		}
		langs = append(langs, *ls)
	}
	sort.Slice(langs, func(i, j int) bool {
		if langs[i].Bytes == langs[j].Bytes {
			return langs[i].Language < langs[j].Language
		}
		return langs[i].Bytes > langs[j].Bytes
	})

	exts := make([]extensionStat, 0, len(extTotals))
	for _, es := range extTotals {
		es.Size = formatBytes(es.Bytes)
		exts = append(exts, *es)
	}
	sort.Slice(exts, func(i, j int) bool {
		if exts[i].Bytes == exts[j].Bytes {
			return exts[i].Extension < exts[j].Extension
		}
		return exts[i].Bytes > exts[j].Bytes
	})

	sort.Slice(files, func(i, j int) bool {
		if files[i].Size == files[j].Size {
			return files[i].Path < files[j].Path
		}
		return files[i].Size > files[j].Size
	})
	limit := len(files)
	if limit > topN {
		limit = topN
	}
	largest := make([]fileSummary, 0, limit)
	for i := 0; i < limit; i++ {
		largest = append(largest, fileSummary{
			Path: files[i].Path,
			Type: strings.TrimPrefix(path.Ext(files[i].Path), "."),
			Size: formatBytes(files[i].Size),
		})
	}

	resolvedRef := treeData.Ref
	if resolvedRef == "" {
		resolvedRef = ref
	}

	out := &languageStatsReport{
		Service:      service,
		Ref:          resolvedRef,
		PathPrefix:   prefix,
		TotalFiles:   len(files),
		TotalBytes:   totalBytes,
		TotalSize:    formatBytes(totalBytes),
		Languages:    langs,
		Extensions:   exts,
		LargestFiles: largest,
	}
	cacheSet(cacheKey, out, refCacheTTL(ref))
	return out, nil
}

func detectLanguage(filePath string) string {
	base := strings.ToLower(path.Base(filePath))
	switch base {
	case "dockerfile":
		return "Docker"
	case "makefile":
		return "Makefile"
	case "go.mod", "go.sum":
		return "Go Module"
	case "cargo.toml":
		return "TOML"
	}
	switch strings.ToLower(path.Ext(filePath)) {
	case ".go":
		return "Go"
	case ".ts", ".tsx":
		return "TypeScript"
	case ".svelte":
		return "Svelte"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "JavaScript"
	case ".css", ".scss":
		return "CSS"
	case ".html":
		return "HTML"
	case ".json":
		return "JSON"
	case ".yaml", ".yml":
		return "YAML"
	case ".md":
		return "Markdown"
	case ".sh", ".bash", ".zsh":
		return "Shell"
	case ".rs":
		return "Rust"
	case ".py":
		return "Python"
	case ".java":
		return "Java"
	case ".kt":
		return "Kotlin"
	case ".rb":
		return "Ruby"
	case ".sql":
		return "SQL"
	case ".tf", ".hcl":
		return "Terraform"
	case ".toml":
		return "TOML"
	case ".xml":
		return "XML"
	case ".svg":
		return "SVG"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return "Image"
	default:
		return "Other"
	}
}

func inspectContextRepo(service, ref string) (*repoReport, error) {
	if ref == "" {
		ref = "HEAD"
	}
	cacheKey := "repo:" + service + "@" + ref
	var cached repoReport
	if cacheGet(cacheKey, &cached) {
		return &cached, nil
	}

	treeData, err := listContextTree(service, ref)
	if err != nil {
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

	report := &repoReport{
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
	}
	cacheSet(cacheKey, report, refCacheTTL(ref))
	return report, nil
}

func readContextFile(service, ref, filePath string) (string, bool) {
	cacheKey := "file:" + service + "@" + ref + ":" + filePath
	var cached cachedFile
	if cacheGet(cacheKey, &cached) {
		return cached.Content, cached.Found
	}

	raw, err := callHost(pluginapi.HostRequestOpGitReadFile, map[string]any{
		"scope":   "context",
		"service": service,
		"ref":     ref,
		"path":    filePath,
	})
	if err != nil {
		cacheSet(cacheKey, cachedFile{Found: false}, refCacheTTL(ref))
		return "", false
	}
	var res struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := decodeAny(raw, &res); err != nil || res.Encoding != "utf8" {
		cacheSet(cacheKey, cachedFile{Found: false}, refCacheTTL(ref))
		return "", false
	}
	if len(res.Content) <= maxCachedFileBytes {
		cacheSet(cacheKey, cachedFile{Found: true, Content: res.Content}, refCacheTTL(ref))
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

func callHost(op pluginapi.HostRequestOp, params any) (any, error) {
	if hostCallImpl == nil {
		return nil, fmt.Errorf("host_call not initialized")
	}
	reqBytes, err := json.Marshal(pluginapi.HostRequest{Op: op, Params: params})
	if err != nil {
		return nil, err
	}
	respBytes := hostCallImpl(reqBytes)
	var resp pluginapi.HostResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		return nil, err
	}
	if !resp.Ok {
		if resp.Error != nil {
			return nil, fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
		}
		return nil, fmt.Errorf("host call %q failed", op)
	}
	return resp.Result, nil
}

func cacheGet(key string, dst any) bool {
	raw, err := callHost(pluginapi.HostRequestOpCacheGet, pluginapi.CacheGetParams{Key: key})
	if err != nil {
		return false
	}
	var res pluginapi.CacheGetResult
	if err := decodeAny(raw, &res); err != nil || !res.Hit {
		return false
	}
	return decodeAny(res.Value, dst) == nil
}

func cacheSet(key string, val any, ttlSeconds int) {
	params := pluginapi.CacheSetParams{
		Key:   key,
		Value: val,
	}
	if ttlSeconds > 0 {
		params.TtlSeconds = ptr(ttlSeconds)
	}
	_, _ = callHost(pluginapi.HostRequestOpCacheSet, params)
}

func cacheDelete(key string) {
	_, _ = callHost(pluginapi.HostRequestOpCacheDelete, pluginapi.CacheDeleteParams{Key: key})
}

func emitEvent(kind pluginapi.EventEnvelopeKind, targetKind pluginapi.TargetKind, service, env, version string, payload any) {
	_, _ = callHost(pluginapi.HostRequestOpEventEmit, map[string]any{
		"kind": kind,
		"target": pluginapi.Target{
			Kind:        ptr(targetKind),
			Service:     ptr(service),
			Environment: ptr(env),
			Version:     ptr(version),
		},
		"payload": payload,
	})
}

func marshalGuestOK(v any) []byte {
	b, err := json.Marshal(pluginapi.GuestResponse{Ok: true, Result: v})
	if err != nil {
		return marshalGuestErr("ERR_INTERNAL", err.Error())
	}
	return b
}

func marshalGuestErr(code, msg string) []byte {
	b, _ := json.Marshal(pluginapi.GuestResponse{
		Ok:    false,
		Error: &pluginapi.ABIError{Code: code, Message: msg},
	})
	return b
}
