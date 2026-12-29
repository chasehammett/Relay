// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/factory"
)

func TestProofType(t *testing.T) {
	for name, want := range map[string]string{
		"a.png": "image/png", "a.JPG": "image/jpeg", "a.jpeg": "image/jpeg", "a.gif": "image/gif",
		"a.webp": "image/webp", "a.mp4": "video/mp4", "a.webm": "video/webm", "a.html": "text/plain; charset=utf-8",
	} {
		if got := proofType(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestVerifyLineActionRefusals(t *testing.T) {
	branch := verificationSource{Revision: "abc"}
	cases := []struct {
		kind   string
		item   factory.Item
		source verificationSource
		want   string
	}{
		{"host", factory.Item{}, verificationSource{}, "needs a local Relay branch"},
		{"host", factory.Item{}, branch, "link a GitHub or GitLab change"},
		{"host", factory.Item{Change: "https://example.test/pr/1"}, branch, ""},
		{"offline", factory.Item{}, branch, "Apple Silicon"},
		{"offline", factory.Item{Status: factory.Running}, verificationSource{Revision: "abc", Worker: true}, "stopped moving"},
		{"offline", factory.Item{Status: factory.Queued}, verificationSource{Revision: "abc", Worker: true}, "stopped moving"},
		{"offline", factory.Item{Status: "done"}, verificationSource{Revision: "abc", Worker: true}, ""},
		{"what", factory.Item{}, branch, "unknown verification action"},
	}
	for _, c := range cases {
		err := verifyLineAction(c.kind, &c.item, c.source)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s %+v: %v, want %q", c.kind, c.item, err, c.want)
		}
	}
}

// The worker's own text is redacted and capped before the panel sees it;
// a reply that is not JSON is an error, not passed through.
func TestRedactWorkerResult(t *testing.T) {
	in, _ := json.Marshal(map[string]string{
		"id": "v1", "revision": "abc", "status": "failed",
		"error":  "token ghp_" + strings.Repeat("a", 36),
		"output": strings.Repeat("x", 30<<10), "extra": "dropped",
	})
	out, err := redactWorkerResult(in)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	json.Unmarshal(out, &got)
	if strings.Contains(got["error"], "ghp_aaaa") {
		t.Errorf("a token reached the panel: %s", got["error"])
	}
	if len(got["output"]) > 25<<10 || got["extra"] != "" || got["id"] != "v1" {
		t.Errorf("output not capped or fields wrong: %d bytes, %v", len(got["output"]), got["extra"])
	}
	if _, err := redactWorkerResult([]byte("not json")); err == nil {
		t.Error("a non-JSON reply was accepted")
	}
}

// Verification is only for the local panel, needs a known item and a real
// action, and the body must be JSON.
func TestItemVerificationRefusals(t *testing.T) {
	ts, f, _ := setup(t, "")
	it, _ := f.Add("x", "")
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/items/nope/verification", ``, 404},
		{"GET", "/api/items/" + it.ID + "/verification", ``, 200},
		{"POST", "/api/items/" + it.ID + "/verification/what", `{}`, 400},
		{"POST", "/api/items/" + it.ID + "/verification/host", `{}`, 400},
	} {
		if code, body := do(t, ts, "", c.method, c.path, c.body); code != c.want {
			t.Errorf("%s %s: %d, want %d (%v)", c.method, c.path, code, c.want, body)
		}
	}
}
