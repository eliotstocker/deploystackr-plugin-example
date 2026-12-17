package main

import (
	"encoding/json"
	"testing"
)

func TestManifestHandshakeAndInspection(t *testing.T) {
	prevHost := hostCallImpl
	defer func() { hostCallImpl = prevHost }()

	hostCallImpl = func(raw []byte) []byte {
		var req hostRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("invalid host request: %v", err)
		}
		switch req.Op {
		case "event.emit":
			return []byte(`{"ok":true,"result":{"emitted":true}}`)
		case "git.list_tree":
			return []byte(`{"ok":true,"result":{"ref":"v1.8.4","entries":[{"path":"go.mod","type":"blob","size":512},{"path":"README.md","type":"blob","size":4096},{"path":"SECURITY.md","type":"blob","size":1024},{"path":"web/package.json","type":"blob","size":420}]}}`)
		case "git.read_file":
			params, _ := json.Marshal(req.Params)
			if string(params) != "" && contains(string(params), "go.mod") {
				return []byte(`{"ok":true,"result":{"encoding":"utf8","content":"module deploystackr\n\nrequire (\n\tgithub.com/tetratelabs/wazero v1.8.2\n\tgopkg.in/yaml.v3 v3.0.1\n)\n"}}`)
			}
			return []byte(`{"ok":true,"result":{"encoding":"utf8","content":"{\"devDependencies\":{\"svelte\":\"^5.0.0\"}}"}}`)
		default:
			return []byte(`{"ok":false,"error":{"code":"ERR_UNKNOWN_OP","message":"unknown"}}`)
		}
	}

	//1. Manifest
	var manResp guestResponse
	_ = json.Unmarshal(handleGuestCall([]byte(`{"op":"manifest"}`)), &manResp)
	if !manResp.OK {
		t.Fatalf("manifest failed: %+v", manResp.Error)
	}

	//2. Handshake
	var hsResp guestResponse
	_ = json.Unmarshal(handleGuestCall([]byte(`{"op":"handshake"}`)), &hsResp)
	if !hsResp.OK {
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
	var diffResp guestResponse
	_ = json.Unmarshal(diffRaw, &diffResp)
	if !diffResp.OK {
		t.Fatalf("enrich.diff failed: %s", string(diffRaw))
	}

	//6. Action inspect_version
	actRaw := handleGuestCall([]byte(`{"op":"action","params":{"action":"inspect_version","service":"deploystackr","version":"v1.8.4"}}`))
	var actResp guestResponse
	_ = json.Unmarshal(actRaw, &actResp)
	if !actResp.OK {
		t.Fatalf("action failed: %s", string(actRaw))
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
