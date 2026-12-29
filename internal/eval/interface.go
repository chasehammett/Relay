// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// A hidden test can only be passed by a solver that builds what it calls.
// When the gold fix introduces a function, type or file and the hidden tests
// use it, but the text a solver reads never names it, the task asks for a
// guess: two correct implementations differ in a name and only the gold one
// passes. These checks find that, so the case is fixed by stating the
// interface in a requirement (a name and a path are not a leak) instead of
// being scored as a model failure.

var (
	// definitions in added gold lines: Go, TypeScript/JavaScript, Python,
	// Java/C#/Kotlin-style classes, Rust.
	defRE = regexp.MustCompile(`^\s*(?:func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)|export\s+(?:default\s+)?(?:async\s+)?(?:function\*?|const|let|class|interface|type|enum)\s+([A-Za-z_$][\w$]*)|def\s+([A-Za-z_]\w*)|(?:public\s+|private\s+|protected\s+)?(?:abstract\s+|final\s+|static\s+)*class\s+([A-Za-z_]\w*)|pub\s+(?:async\s+)?fn\s+([A-Za-z_]\w*)|type\s+([A-Za-z_]\w*)\s+(?:struct|interface))`)
	// module paths a test imports: import ... from "x", import("x"), require("x").
	importRE = regexp.MustCompile(`(?:from\s+|import\s*\(\s*|require\s*\(\s*)["']([^"']+)["']`)
	wordRE   = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// InterfaceFindings reports the names and files the hidden tests need that
// the gold fix creates and the task text does not mention.
func InterfaceFindings(in *Instance, text string) []Finding {
	testAdded, _ := patchLines(in.TestPatch)
	var out []Finding
	if missing := unstatedNames(in, testAdded, text); len(missing) > 0 {
		out = append(out, Finding{Code: CodeInterfaceUnstated,
			Detail: fmt.Sprintf("the hidden tests call %s, which the gold fix creates and the task text never names: state the interface in a requirement", strings.Join(missing, ", "))})
	}
	if files := unstatedFiles(in, testAdded, text); len(files) > 0 {
		out = append(out, Finding{Code: CodeInterfaceUnstated,
			Detail: fmt.Sprintf("the hidden tests import %s, which the gold fix creates and the task text never names", strings.Join(files, ", "))})
	}
	return out
}

// newDefinitions are the names the gold fix defines that did not exist.
func newDefinitions(patch string) map[string]bool {
	added, removed := patchLines(patch)
	defined := map[string]bool{}
	for _, l := range added {
		for _, m := range defRE.FindAllStringSubmatch(l, -1) {
			if n := firstOf(m[1:]...); len(n) >= 3 && !strings.HasPrefix(n, "Test") {
				defined[n] = true
			}
		}
	}
	for _, l := range removed { // a name that existed before the fix is not new
		for _, m := range defRE.FindAllStringSubmatch(l, -1) {
			delete(defined, firstOf(m[1:]...))
		}
	}
	return defined
}

// unstatedNames are the new names the tests use and the text never states.
func unstatedNames(in *Instance, testAdded []string, text string) []string {
	defined := newDefinitions(in.Patch)
	used := map[string]bool{}
	for _, l := range testAdded {
		for _, w := range wordRE.FindAllString(l, -1) {
			if defined[w] {
				used[w] = true
			}
		}
	}
	var missing []string
	for w := range used {
		if !containsWord([]string{text}, w) {
			missing = append(missing, w)
		}
	}
	sort.Strings(missing)
	return missing
}

// unstatedFiles are the new files the tests import and the text never names.
func unstatedFiles(in *Instance, testAdded []string, text string) []string {
	lower := strings.ToLower(text)
	created := newFilesSet(in.Patch)
	var files []string
	for _, l := range testAdded {
		for _, m := range importRE.FindAllStringSubmatch(l, -1) {
			if f := createdModule(m[1], created); f != "" && !strings.Contains(lower, strings.ToLower(strings.TrimSuffix(f, path.Ext(f)))) {
				files = append(files, f)
			}
		}
	}
	sort.Strings(files)
	return dedupe(files)
}

func newFilesSet(patch string) map[string]bool {
	m := map[string]bool{}
	for _, f := range newFiles(patch) {
		m[f] = true
	}
	return m
}

// createdModule maps an import specifier to a file the gold fix creates, by
// its path without extension or leading ../ and ./ parts.
func createdModule(spec string, created map[string]bool) string {
	s := strings.TrimPrefix(spec, "@/")
	for strings.HasPrefix(s, "../") || strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "../"), "./")
	}
	if s == "" {
		return ""
	}
	for f := range created {
		base := strings.TrimSuffix(f, path.Ext(f))
		if base == s || strings.HasSuffix(base, "/"+s) || strings.TrimSuffix(base, "/index") == s {
			return f
		}
	}
	return ""
}

func dedupe(ss []string) []string {
	var out []string
	for i, s := range ss {
		if i == 0 || s != ss[i-1] {
			out = append(out, s)
		}
	}
	return out
}
