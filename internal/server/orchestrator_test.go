// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestOrchestratorReviewsBeforeDispatch(t *testing.T) {
	ts, f, _ := setup(t, "")
	f.Stop("keep the test line paused")
	body := `{"task":"Fix the clamp","acceptance":"Values over the upper limit return the upper limit"}`
	code, plan := do(t, ts, "", http.MethodPost, "/api/orchestrator/draft", body)
	if code != 200 || plan["id"] == nil || plan["base"] == nil || len(f.Store.List()) != 0 {
		t.Fatalf("draft: %d %v, items=%d", code, plan, len(f.Store.List()))
	}
	submit := func(id any, task string) (int, map[string]any) {
		b, err := json.Marshal(map[string]any{"id": id, "task": task, "acceptance": plan["acceptance"]})
		if err != nil {
			t.Fatal(err)
		}
		return do(t, ts, "", http.MethodPost, "/api/orchestrator/send", string(b))
	}
	if code, _ := submit(plan["id"], "Edited task"); code != http.StatusConflict {
		t.Fatalf("changed brief returned %d", code)
	}

	git(t, f.Repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-qm", "move base")
	if code, _ := submit(plan["id"], "Fix the clamp"); code != http.StatusConflict || len(f.Store.List()) != 0 {
		t.Fatalf("stale draft returned %d, items=%d", code, len(f.Store.List()))
	}

	code, plan = do(t, ts, "", http.MethodPost, "/api/orchestrator/draft", body)
	if code != 200 {
		t.Fatalf("refreshed draft: %d %v", code, plan)
	}
	code, item := submit(plan["id"], "Fix the clamp")
	if code != 200 || item["base"] != plan["base"] || item["plan_id"] != plan["id"] {
		t.Fatalf("dispatch: %d %v", code, item)
	}
	code, replay := submit(plan["id"], "Fix the clamp")
	if code != 200 || replay["id"] != item["id"] || len(f.Store.List()) != 1 {
		t.Fatalf("dispatch replay: %d %v", code, replay)
	}
}
