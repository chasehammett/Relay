// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/team"
)

func TestTeamChannelOnThePanel(t *testing.T) {
	ts, _, _ := setup(t, "")
	if code, out := do(t, ts, "", "GET", "/api/team", ""); code != 200 || out["enabled"] != false {
		t.Fatalf("team off: %d %v", code, out)
	}
	if code, _ := do(t, ts, "", "POST", "/api/team", `{"text":"hi"}`); code != 409 {
		t.Fatalf("posting with the team off: %d", code)
	}

	on := strings.Replace(cfgJSON, `"x_keep": 1`, `"x_keep": 1, "team": {"enabled": true}`, 1)
	ts, f, _ := setupWith(t, "", on)
	b := f.Board()
	b.Post(team.Message{From: "build#f-1/t1", Kind: team.KindClaim, Files: []string{"a.go"}})
	b.Post(team.Message{From: "build#f-1/t1", Kind: team.KindNote, Text: "a.go now exports Parse"})
	if code, _ := do(t, ts, "", "POST", "/api/team", `{"text":"keep Parse backward compatible","to":"build#f-1/t1"}`); code != 200 {
		t.Fatalf("human post: %d", code)
	}
	if code, _ := do(t, ts, "", "POST", "/api/team", `{"text":"x","kind":"claim"}`); code != 400 {
		t.Fatalf("a human cannot post claims: %d", code)
	}
	if code, _ := do(t, ts, "", "POST", "/api/team", `{"text":"   "}`); code != 400 {
		t.Fatalf("empty post: %d", code)
	}
	code, out := do(t, ts, "", "GET", "/api/team?since=1", "")
	msgs, _ := out["messages"].([]any)
	if code != 200 || len(msgs) != 2 {
		t.Fatalf("feed after #1: %d %v", code, out)
	}
	human := msgs[1].(map[string]any)
	if human["from"] != "human" || human["to"] != "build#f-1/t1" || human["text"] != "keep Parse backward compatible" {
		t.Fatalf("your message is posted as human: %v", human)
	}
	if claims := out["claims"].(map[string]any); claims["a.go"] != "build#f-1/t1" {
		t.Fatalf("claims: %v", out["claims"])
	}
}

// Proof files are served from inside the visit's proof folder only.
func TestProofFilesStayInTheirFolder(t *testing.T) {
	ts, f, _ := setup(t, "")
	it, err := f.Add("Proved", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := f.Store.ProofDir(it.ID, "prove-1")
	os.MkdirAll(filepath.Join(dir, "shots"), 0o750)
	os.WriteFile(filepath.Join(dir, "shots", "home.png"), []byte("\x89PNG"), 0o600)
	os.WriteFile(filepath.Join(dir, "page.html"), []byte("<script>alert(1)</script>"), 0o600)
	os.Symlink("/etc/passwd", filepath.Join(dir, "leak.txt"))
	os.WriteFile(filepath.Join(f.Store.ItemDir(it.ID), "secret.txt"), []byte("s3cret"), 0o600)

	get := func(path string) (int, string, string) {
		resp, err := http.Get(ts.URL + "/api/items/" + it.ID + "/proof/" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	if code, ct, body := get("prove-1/shots/home.png"); code != 200 || ct != "image/png" || body != "\x89PNG" {
		t.Fatalf("picture: %d %s %q", code, ct, body)
	}
	if code, ct, _ := get("prove-1/page.html"); code != 200 || !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("html is served as text, never as a page: %d %s", code, ct)
	}
	for _, p := range []string{"prove-1/leak.txt", "prove-1/../../secret.txt", "prove-1/%2e%2e/%2e%2e/secret.txt", "..%2fsecret.txt/x", "prove-1/shots", "nope-1/home.png"} {
		if code, _, body := get(p); code == 200 || strings.Contains(body, "root:") || strings.Contains(body, "s3cret") {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
}
