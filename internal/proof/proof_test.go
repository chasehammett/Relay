// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package proof

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollect(t *testing.T) {
	work, out := t.TempDir(), filepath.Join(t.TempDir(), "proof")
	os.WriteFile(filepath.Join(work, "app.txt"), []byte("hello"), 0o600)
	os.WriteFile(filepath.Join(t.TempDir(), "secret"), []byte("s"), 0o600)

	p := Collect(context.Background(), Spec{Run: `cp app.txt "$RELAY_PROOF_DIR/page.log" && printf PNG > "$RELAY_PROOF_DIR/home.png" && ln -s /etc/passwd "$RELAY_PROOF_DIR/leak.txt" && echo clicked through`}, work, out)
	if !p.OK || p.Missing() != "" {
		t.Fatalf("proof: %+v (%s)", p, p.Missing())
	}
	if got := strings.Join(p.Evidence(), ","); got != "home.png,page.log" {
		t.Fatalf("evidence skips links and relay's own output: %s", got)
	}
	if got := strings.Join(p.Images(), ","); got != "home.png" {
		t.Fatalf("images: %s", got)
	}
	sum := p.Summary(4000)
	for _, want := range []string{"succeeded", "--- page.log ---\nhello", "clicked through"} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary lacks %q:\n%s", want, sum)
		}
	}
	if strings.Contains(sum, "root:") {
		t.Fatal("a link out of the proof directory must not be read")
	}

	if why := Collect(context.Background(), Spec{Run: "echo all good"}, work, out).Missing(); !strings.Contains(why, "wrote no evidence") {
		t.Fatalf("output alone is not proof: %q", why)
	}
	if why := Collect(context.Background(), Spec{Run: `touch "$RELAY_PROOF_DIR/x.png"; exit 3`}, work, out).Missing(); !strings.Contains(why, "failed") {
		t.Fatalf("a failing command is not proof: %q", why)
	}
	if _, err := os.Stat(filepath.Join(out, "home.png")); !os.IsNotExist(err) {
		t.Fatal("each collection starts from an empty directory")
	}
	if (Proof{}).Missing() != "" {
		t.Fatal("no command, nothing missing")
	}
}
