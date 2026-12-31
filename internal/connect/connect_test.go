// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package connect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chasehammett/relay/internal/keys"
)

// fakeProvider answers /models for the key "good" and refuses others.
func fakeProvider(t *testing.T, id string) Provider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if id == "anthropic" {
			auth = "Bearer " + r.Header.Get("x-api-key")
			if r.Header.Get("anthropic-version") == "" {
				http.Error(w, "no version", http.StatusBadRequest)
				return
			}
		}
		switch {
		case r.URL.Path == "/models" && (id == "openrouter" || auth == "Bearer good"):
			_, _ = w.Write([]byte(`{"data":[{"id":"models/zeta"},{"id":"alpha"}]}`))
		case r.URL.Path == "/key" && auth == "Bearer good":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case id == "gemini":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"API key not valid: bad"}}`))
		default:
			http.Error(w, "no", http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	p, err := Find(id)
	if err != nil {
		t.Fatal(err)
	}
	p.BaseURL = srv.URL
	return p
}

func TestSaveKeyChecksFirst(t *testing.T) {
	t.Setenv("RELAY_KEYS_FILE", filepath.Join(t.TempDir(), "keys.json"))
	ctx := context.Background()
	for _, id := range []string{"openai", "anthropic", "gemini", "xai", "openrouter"} {
		p := fakeProvider(t, id)
		t.Setenv(p.KeyEnv, "")
		_, err := SaveKey(ctx, p, "bad")
		if err == nil {
			t.Errorf("%s: a bad key was saved", id)
		} else if id == "gemini" && (!strings.Contains(err.Error(), "API key not valid: ***") || strings.Contains(err.Error(), "bad")) {
			t.Errorf("gemini reason, key masked: %v", err)
		}
		if keys.Lookup(p.KeyEnv) != "" {
			t.Errorf("%s: bad key stored", id)
		}
		models, err := SaveKey(ctx, p, " good\n")
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if len(models) != 2 || models[0] != "alpha" || models[1] != "zeta" {
			t.Errorf("%s: models %v", id, models)
		}
		if s := Check(ctx, p); !s.Connected || s.Source != "relay" {
			t.Errorf("%s: %+v", id, s)
		}
		if err := Forget(p); err != nil || Check(ctx, p).Connected {
			t.Errorf("%s: forget: %v", id, err)
		}
	}
	if _, err := SaveKey(ctx, Providers[0], "x"); err == nil {
		t.Error("a plan took a key")
	}
	if _, err := SaveKey(ctx, fakeProvider(t, "xai"), "  "); err == nil {
		t.Error("an empty key was accepted")
	}
}

func TestCheckPlansAndAWS(t *testing.T) {
	t.Setenv("RELAY_KEYS_FILE", filepath.Join(t.TempDir(), "keys.json"))
	oldPlan, oldAWS := planSignedIn, awsIdentity
	t.Cleanup(func() { planSignedIn, awsIdentity = oldPlan, oldAWS })
	planSignedIn = func(_ context.Context, id string) error {
		if id == "codex" {
			return nil
		}
		return errors.New("sign in")
	}
	awsIdentity = func(context.Context, string) (string, error) { return "arn:aws:iam::1:user/chase", nil }
	oldBin := findBinary
	t.Cleanup(func() { findBinary = oldBin })
	findBinary = func(string) (string, error) { return "/bin/claude", nil }
	t.Setenv("XAI_API_KEY", "from-env")
	got := map[string]Status{}
	for _, s := range List(context.Background()) {
		got[s.ID] = s
	}
	if !got["codex"].Connected || got["claude"].Connected || !got["aws"].Connected || got["aws"].Detail != "signed in as arn:aws:iam::1:user/chase" || got["claude"].Detail != "not signed in yet" {
		t.Errorf("plans and aws: %+v %+v %+v", got["codex"], got["claude"], got["aws"])
	}
	if s := got["xai"]; !s.Connected || s.Source != "environment" || got["gemini"].Connected {
		t.Errorf("keys: %+v %+v", s, got["gemini"])
	}
}

func TestAgents(t *testing.T) {
	ctx := context.Background()
	for id, want := range map[string]string{"gemini": "openai", "xai": "openai", "openrouter": "openai", "openai": "openai", "anthropic": "anthropic"} {
		p, _ := Find(id)
		spec, err := Agent(ctx, p, "m1")
		if err != nil || spec.Type != want || spec.ModelID != "m1" {
			t.Errorf("%s: %+v %v", id, spec, err)
		}
		if id == "gemini" && (spec.APIKeyEnv != "GEMINI_API_KEY" || spec.BaseURL != p.BaseURL) {
			t.Errorf("gemini key and url: %+v", spec)
		}
		if id == "openai" && (spec.BaseURL != "" || spec.APIKeyEnv != "") {
			t.Errorf("openai uses the defaults: %+v", spec)
		}
		if _, err := Agent(ctx, p, ""); err == nil {
			t.Errorf("%s: no model accepted", id)
		}
	}
	p, _ := Find("aws")
	if spec, err := Agent(ctx, p, ""); err != nil || spec.Type != "bedrock" || spec.ModelID != p.Model {
		t.Errorf("aws: %+v %v", spec, err)
	}
	if AgentName(Providers[0]) != "codex-login" || AgentName(p) != "aws" {
		t.Error("agent names")
	}
	if _, err := Find("nope"); !errors.Is(err, ErrUnknown) {
		t.Error("unknown provider")
	}
	cfgFile := filepath.Join(t.TempDir(), "config")
	t.Setenv("AWS_CONFIG_FILE", cfgFile)
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	if !NeedsTerminal([]string{"/usr/bin/aws", "login"}) || NeedsTerminal([]string{"aws", "sso", "login"}) {
		t.Error("the first aws login asks for a region")
	}
	_ = os.WriteFile(cfgFile, []byte("[default]\nregion = us-east-1\n"), 0o600)
	if NeedsTerminal([]string{"/usr/bin/aws", "login"}) {
		t.Error("with a region set, the app can run aws login")
	}
	if _, err := LoginCommand(fakeProvider(t, "xai")); err == nil {
		t.Error("a key provider has no sign-in")
	}
}
