// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAndCopyDesktopOnly(t *testing.T) {
	_, f, _ := setup(t, "")
	var opened, copied string
	oldOpen, oldCopy := openBrowser, copyText
	t.Cleanup(func() { openBrowser, copyText = oldOpen, oldCopy })
	openBrowser = func(u string) error { opened = u; return nil }
	copyText = func(s string) error { copied = s; return nil }
	post := func(h http.Handler, path, body string) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Host = "127.0.0.1:7070"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	web := (&Server{F: f}).Handler()
	if post(web, "/api/open", `{"url":"https://console.x.ai"}`) != 404 || post(web, "/api/clipboard", `{"text":"x"}`) != 404 || opened != "" {
		t.Fatal("the browser page must not open links or copy through relay")
	}
	app := (&Server{F: f, Desktop: true}).Handler()
	if c := post(app, "/api/open", `{"url":"https://console.x.ai"}`); c != 200 || opened != "https://console.x.ai" {
		t.Errorf("open: %d %q", c, opened)
	}
	for _, bad := range []string{`{"url":"file:///etc/passwd"}`, `{"url":"javascript:alert(1)"}`, `{"url":"open -a Calculator"}`} {
		if c := post(app, "/api/open", bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	if c := post(app, "/api/clipboard", `{"text":"aws login"}`); c != 200 || copied != "aws login" {
		t.Errorf("copy: %d %q", c, copied)
	}
	if post(app, "/api/clipboard", `{"text":""}`) != 400 {
		t.Error("empty copy")
	}
}
