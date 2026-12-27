// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	offline "github.com/chasehammett/relay/examples/offline-verification"
	"github.com/chasehammett/relay/internal/factory"
)

func TestLineVerification(t *testing.T) {
	if !offline.Available() {
		t.Skip("bundled verifier requires Node")
	}
	ts, f, _ := setup(t, "")
	repo := f.Repo
	if err := os.WriteFile(filepath.Join(repo, "proof.test.mjs"), []byte("import test from 'node:test';\ntest('local fixture', () => {});\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "proof.test.mjs")
	git(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", "fixture")
	git(t, repo, "branch", "relay/fixture/integration")
	item, err := f.Store.Add("Verify fixture", "", "approve")
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Store.Update(item.ID, func(it *factory.Item) error {
		it.Status, it.Branch = factory.Waiting, "relay/fixture/integration"
		it.Change = "https://github.com/fixture/project/pull/9"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/items/" + item.ID + "/verification"
	code, source := do(t, ts, "", http.MethodGet, path, "")
	revision, ok := source["revision"].(string)
	if code != 200 || !ok || len(revision) != 40 {
		t.Fatalf("item source: %d %v", code, source)
	}

	snapshotBytes, err := os.ReadFile("../../examples/offline-verification/examples/host-evidence-demo.json")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := strings.ReplaceAll(string(snapshotBytes), strings.Repeat("a", 40), revision)
	snapshot = strings.ReplaceAll(snapshot, "2026-12-27T20:42:54.869Z", time.Now().UTC().Format(time.RFC3339))
	code, result := do(t, ts, "", http.MethodPost, path+"/host", snapshot)
	if code != 200 {
		t.Fatalf("review evidence: %d %v", code, result)
	}
	evidence := result["providerEvidence"].(map[string]any)
	checks := evidence["checks"].([]any)
	for index, want := range []string{"failed", "passed", "unknown"} {
		if got := checks[index].(map[string]any)["state"]; got != want {
			t.Fatalf("check %d: got %q, want %q", index, got, want)
		}
	}
	if code, _ := do(t, ts, "", http.MethodPost, path+"/host", strings.ReplaceAll(snapshot, "/pull/9", "/pull/10")); code != 400 {
		t.Fatalf("mismatched change returned %d", code)
	}

	if source["worker"] != true || os.Getenv("RELAY_VERIFY_WORKER_TEST") != "1" {
		return
	}
	input := map[string]any{"revision": revision, "test": "proof.test.mjs", "files": []string{}, "expectedTests": 1}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	code, result = do(t, ts, "", http.MethodPost, path+"/offline", string(body))
	if code != 200 || result["status"] != "succeeded" || !strings.Contains(result["output"].(string), "# pass 1") {
		t.Fatalf("offline worker: %d %v", code, result)
	}
}
