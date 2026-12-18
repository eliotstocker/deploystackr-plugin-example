package main

import (
	"encoding/json"
	"testing"

	"github.com/eliotstocker/deploystackr-plugin-example/pluginapi"
)

func TestManifestHandshakeAndInspection(t *testing.T) {
	prevHost := hostCallImpl
	defer func() { hostCallImpl = prevHost }()

	memCache := make(map[string]any)
	listTreeCalls := 0
	readFileCalls := 0
	cacheDeletes := 0

	hostCallImpl = func(raw []byte) []byte {
		var req pluginapi.HostRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("invalid host request: %v", err)
		}
		switch req.Op {
		case pluginapi.HostRequestOpEventEmit:
			return []byte(`{"ok":true,"result":{"emitted":true}}`)
		case pluginapi.HostRequestOpCacheGet:
			var p pluginapi.CacheGetParams
			_ = decodeAny(req.Params, &p)
			if v, ok := memCache[p.Key]; ok {
				b, _ := json.Marshal(pluginapi.HostResponse{
					Ok:     true,
					Result: pluginapi.CacheGetResult{Hit: true, Value: v},
				})
				return b
			}
			return []byte(`{"ok":true,"result":{"hit":false}}`)
		case pluginapi.HostRequestOpCacheSet:
			var p pluginapi.CacheSetParams
			_ = decodeAny(req.Params, &p)
			memCache[p.Key] = p.Value
			return []byte(`{"ok":true,"result":{"stored":true,"ttl_seconds":600}}`)
		case pluginapi.HostRequestOpCacheDelete:
			cacheDeletes++
			var p pluginapi.CacheDeleteParams
			_ = decodeAny(req.Params, &p)
			_, existed := memCache[p.Key]
			delete(memCache, p.Key)
			b, _ := json.Marshal(pluginapi.HostResponse{
				Ok:     true,
				Result: pluginapi.CacheDeleteResult{Deleted: existed},
			})
			return b
		case pluginapi.HostRequestOpGitListTree:
			listTreeCalls++
			return []byte(`{"ok":true,"result":{"ref":"v1.8.4","entries":[{"path":"go.mod","type":"blob","size":512},{"path":"README.md","type":"blob","size":4096},{"path":"SECURITY.md","type":"blob","size":1024},{"path":"web/package.json","type":"blob","size":420}]}}`)
		case pluginapi.HostRequestOpGitReadFile:
			readFileCalls++
			params, _ := json.Marshal(req.Params)
			if string(params) != "" && contains(string(params), "go.mod") {
				return []byte(`{"ok":true,"result":{"encoding":"utf8","content":"module deploystackr\n\nrequire (\n\tgithub.com/tetratelabs/wazero v1.8.2\n\tgopkg.in/yaml.v3 v3.0.1\n)\n"}}`)
			}
			if string(params) != "" && contains(string(params), "web/package.json") {
				return []byte(`{"ok":true,"result":{"encoding":"utf8","content":"{\"devDependencies\":{\"svelte\":\"^5.0.0\"}}"}}`)
			}
			return []byte(`{"ok":false,"error":{"code":"ERR_GIT","message":"file not found"}}`)
		default:
			return []byte(`{"ok":false,"error":{"code":"ERR_UNKNOWN_OP","message":"unknown"}}`)
		}
	}

	//1. Manifest
	var manResp pluginapi.GuestResponse
	_ = json.Unmarshal(handleGuestCall([]byte(`{"op":"manifest"}`)), &manResp)
	if !manResp.Ok {
		t.Fatalf("manifest failed: %+v", manResp.Error)
	}

	//2. Handshake
	var hsResp pluginapi.GuestResponse
	_ = json.Unmarshal(handleGuestCall([]byte(`{"op":"handshake"}`)), &hsResp)
	if !hsResp.Ok {
		t.Fatalf("handshake failed: %+v", hsResp.Error)
	}

	//3. Enrich service
	svcRaw := handleGuestCall([]byte(`{"op":"enrich.service","params":{"service":{"service":"deploystackr","environments":{"staging":{}}}}}`))
	var svcResp struct {
		OK     bool `json:"ok"`
		Result struct {
			Service      repoReport            `json:"service"`
			Environments map[string]repoReport `json:"environments"`
		} `json:"result"`
	}
	if err := json.Unmarshal(svcRaw, &svcResp); err != nil || !svcResp.OK {
		t.Fatalf("enrich.service failed: %s", string(svcRaw))
	}
	if svcResp.Result.Service.Stack != "Go + Node.js" || svcResp.Result.Service.DepCount != 3 || !svcResp.Result.Service.HasSecurity {
		t.Fatalf("unexpected service report: %+v", svcResp.Result.Service)
	}

	//4. Enrich versions
	verRaw := handleGuestCall([]byte(`{"op":"enrich.versions","params":{"service":{"service":"deploystackr"},"versions":[{"version":"v1.8.4"}]}}`))
	var verResp struct {
		OK     bool `json:"ok"`
		Result struct {
			Versions map[string]repoReport `json:"versions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(verRaw, &verResp); err != nil || !verResp.OK {
		t.Fatalf("enrich.versions failed: %s", string(verRaw))
	}
	if verResp.Result.Versions["v1.8.4"].FileCount != 4 {
		t.Fatalf("unexpected version file count: %+v", verResp.Result.Versions["v1.8.4"])
	}

	//5. Enrich diff
	diffRaw := handleGuestCall([]byte(`{"op":"enrich.diff","params":{"service":"deploystackr","diff":{"commits":[{"author_email":"a@b.com","pr_number":10}]}}}`))
	var diffResp pluginapi.GuestResponse
	_ = json.Unmarshal(diffRaw, &diffResp)
	if !diffResp.Ok {
		t.Fatalf("enrich.diff failed: %s", string(diffRaw))
	}

	//6. Action inspect_version (hits cache populated by enrich.versions without calling git.list_tree or git.read_file again)
	callsBeforeAction := listTreeCalls
	readsBeforeAction := readFileCalls
	actRaw := handleGuestCall([]byte(`{"op":"action","params":{"action":"inspect_version","service":"deploystackr","version":"v1.8.4"}}`))
	var actResp pluginapi.GuestResponse
	_ = json.Unmarshal(actRaw, &actResp)
	if !actResp.Ok {
		t.Fatalf("action failed: %s", string(actRaw))
	}
	if listTreeCalls != callsBeforeAction || readFileCalls != readsBeforeAction {
		t.Fatalf("expected second inspection of v1.8.4 to hit cache, got trees %d->%d reads %d->%d", callsBeforeAction, listTreeCalls, readsBeforeAction, readFileCalls)
	}

	//7. Direct tree + positive/negative file lookups on v1.8.4 hit cache with zero host git calls
	if _, err := listContextTree("deploystackr", "v1.8.4"); err != nil {
		t.Fatalf("listContextTree failed: %v", err)
	}
	if content, ok := readContextFile("deploystackr", "v1.8.4", "go.mod"); !ok || !contains(content, "wazero") {
		t.Fatalf("expected cached go.mod hit, got ok=%v content=%q", ok, content)
	}
	if _, ok := readContextFile("deploystackr", "v1.8.4", "package.json"); ok {
		t.Fatalf("expected negative cached miss for package.json")
	}
	if listTreeCalls != callsBeforeAction || readFileCalls != readsBeforeAction {
		t.Fatalf("expected cached tree/file lookups to make 0 git calls, got trees %d->%d reads %d->%d", callsBeforeAction, listTreeCalls, readsBeforeAction, readFileCalls)
	}

	//8. Manual inspect_service action invalidates HEAD caches via cache.delete, refreshes tree, and reuses resolved ref file caches
	rescanRaw := handleGuestCall([]byte(`{"op":"action","params":{"action":"inspect_service","service":"deploystackr"}}`))
	var rescanResp pluginapi.GuestResponse
	_ = json.Unmarshal(rescanRaw, &rescanResp)
	if !rescanResp.Ok {
		t.Fatalf("inspect_service action failed: %s", string(rescanRaw))
	}
	if cacheDeletes < 2 {
		t.Fatalf("expected HEAD report & tree cache deletion on inspect_service, got %d", cacheDeletes)
	}
	if listTreeCalls != callsBeforeAction+1 {
		t.Fatalf("expected HEAD tree re-fetch after invalidation, got %d->%d", callsBeforeAction, listTreeCalls)
	}
	if readFileCalls != readsBeforeAction {
		t.Fatalf("expected resolved ref v1.8.4 files to stay cached across HEAD rescan, got reads %d->%d", readsBeforeAction, readFileCalls)
	}

	//9. MCP language_stats action (reuses cached v1.8.4 tree; tests unfiltered + path_prefix + top_n)
	treesBeforeStats := listTreeCalls
	statsRaw := handleGuestCall([]byte(`{"op":"action","params":{"action":"language_stats","service":"deploystackr","input":{"version":"v1.8.4","top_n":2}}}`))
	var statsWrap struct {
		Ok     bool `json:"ok"`
		Result struct {
			Result languageStatsReport `json:"result"`
		} `json:"result"`
	}
	if err := json.Unmarshal(statsRaw, &statsWrap); err != nil || !statsWrap.Ok {
		t.Fatalf("language_stats failed: %s (err=%v)", string(statsRaw), err)
	}
	st := statsWrap.Result.Result
	if st.TotalFiles != 4 || st.TotalBytes != 6052 || len(st.LargestFiles) != 2 || len(st.Languages) < 3 {
		t.Fatalf("unexpected language_stats report: %+v", st)
	}
	if st.Languages[0].Language != "Markdown" || st.Languages[0].Files != 2 {
		t.Fatalf("expected Markdown top language by bytes, got: %+v", st.Languages)
	}

	filteredRaw := handleGuestCall([]byte(`{"op":"action","params":{"action":"language_stats","service":"deploystackr","input":{"version":"v1.8.4","path_prefix":"web/"}}}`))
	var filteredWrap struct {
		Ok     bool `json:"ok"`
		Result struct {
			Result languageStatsReport `json:"result"`
		} `json:"result"`
	}
	if err := json.Unmarshal(filteredRaw, &filteredWrap); err != nil || !filteredWrap.Ok {
		t.Fatalf("filtered language_stats failed: %s", string(filteredRaw))
	}
	fst := filteredWrap.Result.Result
	if fst.TotalFiles != 1 || fst.TotalBytes != 420 || len(fst.Languages) != 1 || fst.Languages[0].Language != "JSON" {
		t.Fatalf("unexpected filtered web/ stats: %+v", fst)
	}
	if listTreeCalls != treesBeforeStats {
		t.Fatalf("expected language_stats to reuse cached v1.8.4 tree, got listTreeCalls %d->%d", treesBeforeStats, listTreeCalls)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
