// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"strings"
	"testing"
)

// The default line's stations use relay's own full playbooks: present,
// small enough for a small model's context, and free of gstack's tools.
func TestStationPlaybooks(t *testing.T) {
	want := map[string][]string{
		"office-hours": {"Challenge the premises", "Alternatives", "Assumptions to confirm", "Success signal"},
		"spec":         {"Acceptance criteria", "Holdout scenarios", "| File | Change |", "Risks and rollback"},
		"autoplan":     {"Decision principles", "Pass 3: engineering", "Blocker", "Never fail for taste"},
		"review":       {"Find the callers", "confidence N/10", "No findings", "Never fail on informational"},
		"qa":           {"Plan before you probe", "Worst cases", "A blocked probe is not a pass", "Never weaken"},
	}
	for name, marks := range want {
		pb := ResolvePlaybook("zstack:"+name, name, t.TempDir(), t.TempDir())
		if pb.Source != "built-in:"+name {
			t.Errorf("%s resolved to %s", name, pb.Source)
		}
		for _, m := range marks {
			if !strings.Contains(pb.Text, m) {
				t.Errorf("%s lacks %q", name, m)
			}
		}
		if len(pb.Text) > 8000 {
			t.Errorf("%s is %d characters; keep station playbooks small for local models", name, len(pb.Text))
		}
		for _, bad := range []string{"gstack", "$B ", "AskUserQuestion", "sections/"} {
			if strings.Contains(pb.Text, bad) {
				t.Errorf("%s mentions %q, which relay's stations do not have", name, bad)
			}
		}
	}
	if !strings.Contains(builtinPlaybooks["blast-radius"], "Blast radius") {
		t.Error("the short built-ins must still be there")
	}
}
