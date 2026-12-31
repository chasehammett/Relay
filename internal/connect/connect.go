// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

// Package connect signs relay in to model providers: coding CLIs paid by a
// monthly plan (Codex with ChatGPT, Claude Code with a Claude account), API
// keys (OpenAI, Anthropic, Gemini, xAI Grok, OpenRouter) and AWS Bedrock. A
// key is checked against the provider before it is saved, and it is saved
// with package keys, never in relay.json.
package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/keys"
	"github.com/chasehammett/relay/internal/subscription"
)

// Kinds of sign-in.
const (
	KindPlan = "plan" // a CLI signed in with a monthly plan
	KindKey  = "key"  // an API key
	KindAWS  = "aws"  // AWS credentials for Bedrock
)

// Provider is one way to connect.
type Provider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Bills   string `json:"bills"`              // who pays, in a few words
	KeyEnv  string `json:"key_env,omitempty"`  // where the key lives
	KeyURL  string `json:"key_url,omitempty"`  // where to make a key
	BaseURL string `json:"base_url,omitempty"` // OpenAI-compatible endpoint
	Model   string `json:"model,omitempty"`    // a sensible first model
	Login   string `json:"login,omitempty"`    // the sign-in command, for a terminal
}

// Providers lists what relay can connect to, in the order the app shows.
var Providers = []Provider{
	{ID: "codex", Name: "ChatGPT (Codex)", Kind: KindPlan, Bills: "your ChatGPT plan", Model: subscription.DefaultCodexModel, Login: "codex login"},
	{ID: "claude", Name: "Claude (Claude Code)", Kind: KindPlan, Bills: "your Claude plan", Login: "claude auth login"},
	{ID: "openai", Name: "OpenAI API", Kind: KindKey, Bills: "per token", KeyEnv: "OPENAI_API_KEY", KeyURL: "https://platform.openai.com/api-keys", BaseURL: config.DefaultOpenAIURL},
	{ID: "anthropic", Name: "Anthropic API", Kind: KindKey, Bills: "per token", KeyEnv: "ANTHROPIC_API_KEY", KeyURL: "https://console.anthropic.com/settings/keys", BaseURL: "https://api.anthropic.com/v1"},
	{ID: "gemini", Name: "Google Gemini", Kind: KindKey, Bills: "per token (Google may require billing)", KeyEnv: "GEMINI_API_KEY", KeyURL: "https://aistudio.google.com/apikey", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai"},
	{ID: "xai", Name: "xAI Grok", Kind: KindKey, Bills: "per token", KeyEnv: "XAI_API_KEY", KeyURL: "https://console.x.ai", BaseURL: "https://api.x.ai/v1"},
	{ID: "openrouter", Name: "OpenRouter", Kind: KindKey, Bills: "per token, many providers", KeyEnv: "OPENROUTER_API_KEY", KeyURL: "https://openrouter.ai/keys", BaseURL: "https://openrouter.ai/api/v1"},
	{ID: "aws", Name: "AWS Bedrock", Kind: KindAWS, Bills: "your AWS account, per token", Model: "global.amazon.ergo-1.0", Login: "aws login"},
}

// ErrUnknown is returned for a provider relay does not know.
var ErrUnknown = errors.New("unknown provider")

// Find returns the provider with id.
func Find(id string) (Provider, error) {
	for _, p := range Providers {
		if p.ID == id {
			return p, nil
		}
	}
	ids := make([]string, len(Providers))
	for i, p := range Providers {
		ids[i] = p.ID
	}
	return Provider{}, fmt.Errorf("%w %q: choose %s", ErrUnknown, id, strings.Join(ids, ", "))
}

// Status is a provider and whether relay can use it now.
type Status struct {
	Provider
	Connected bool   `json:"connected"`
	Source    string `json:"source,omitempty"` // environment, relay, plan, aws
	Detail    string `json:"detail"`
}

// Hooks let tests stand in for the outside world.
var (
	httpClient = &http.Client{Timeout: 15 * time.Second}
	// planSignedIn reports whether a CLI is installed and signed in with a plan.
	planSignedIn = func(ctx context.Context, id string) error {
		spec, status, err := subscription.Profile(id, "")
		if err != nil {
			return err
		}
		bin, err := subscription.Binary(id)
		if err != nil {
			return err
		}
		return subscription.SignedIn(ctx, id, bin, status, spec.Env)
	}
	findBinary = subscription.Binary
	// awsIdentity asks AWS who the current credentials belong to.
	awsIdentity = func(ctx context.Context, profile string) (string, error) {
		bin, err := exec.LookPath("aws")
		if err != nil {
			return "", errors.New("install the AWS CLI (brew install awscli), then sign in")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		args := []string{"sts", "get-caller-identity", "--output", "json"}
		if profile != "" {
			args = append(args, "--profile", profile)
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = append(os.Environ(), "AWS_EC2_METADATA_DISABLED=true") // a laptop has no instance metadata; asking for it stalls
		out, err := cmd.Output()
		if err != nil {
			return "", errors.New("not signed in to AWS yet")
		}
		var id struct{ Arn string }
		_ = json.Unmarshal(out, &id)
		return id.Arn, nil
	}
)

// Check reports whether p can be used now. It reaches the provider only
// for AWS (to ask who you are) and the plan CLIs (to ask if signed in);
// for keys it says where the key is.
func Check(ctx context.Context, p Provider) Status {
	s := Status{Provider: p}
	switch p.Kind {
	case KindPlan:
		if err := planSignedIn(ctx, p.ID); err != nil {
			s.Detail = "not signed in yet"
			if _, berr := findBinary(p.ID); berr != nil {
				s.Detail = berr.Error()
			}
			return s
		}
		s.Connected, s.Source, s.Detail = true, "plan", "signed in; billed to "+p.Bills
	case KindKey:
		switch keys.Source(p.KeyEnv) {
		case "environment":
			s.Connected, s.Source, s.Detail = true, "environment", p.KeyEnv+" is set in the environment"
		case "relay":
			s.Connected, s.Source, s.Detail = true, "relay", "key saved with relay"
		default:
			s.Detail = "add an API key from " + p.KeyURL
		}
	case KindAWS:
		arn, err := awsIdentity(ctx, os.Getenv("AWS_PROFILE"))
		if err != nil {
			s.Detail = err.Error()
			return s
		}
		s.Connected, s.Source, s.Detail = true, "aws", "signed in as "+arn
	}
	return s
}

// List checks every provider, at the same time.
func List(ctx context.Context) []Status {
	out := make([]Status, len(Providers))
	done := make(chan struct{})
	for i, p := range Providers {
		go func() { out[i] = Check(ctx, p); done <- struct{}{} }()
	}
	for range Providers {
		<-done
	}
	return out
}

// Models lists the models a key-based provider serves, with key (or the
// saved key when key is empty). It is also how a key is checked.
func Models(ctx context.Context, p Provider, key string) ([]string, error) {
	if p.Kind != KindKey {
		return nil, fmt.Errorf("%s has no model list to fetch", p.Name)
	}
	if key == "" {
		key = keys.Lookup(p.KeyEnv)
	}
	if key == "" {
		return nil, fmt.Errorf("no %s yet: add a key from %s", p.KeyEnv, p.KeyURL)
	}
	url := strings.TrimRight(p.BaseURL, "/") + "/models"
	if p.ID == "openrouter" {
		url = strings.TrimRight(p.BaseURL, "/") + "/key" // its model list is public; this one needs a good key
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if p.ID == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", p.Name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch resp.StatusCode / 100 {
	case 2:
	case 4: // 400 too: Gemini and xAI answer a bad key with it
		return nil, fmt.Errorf("%s turned the key down (HTTP %d%s): check it was copied whole and is active", p.Name, resp.StatusCode, reason(body, key))
	default:
		return nil, fmt.Errorf("%s answered HTTP %d%s; try again in a minute", p.Name, resp.StatusCode, reason(body, key))
	}
	if p.ID == "openrouter" {
		return openRouterModels(ctx, p)
	}
	return parseModels(body)
}

// reason is the provider's own error message, short, with the key masked.
func reason(body []byte, key string) string {
	var e struct {
		Error any `json:"error"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			msg, _ = v["message"].(string)
		}
	}
	if msg == "" {
		return ""
	}
	if key != "" {
		msg = strings.ReplaceAll(msg, key, "***")
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return ": " + msg
}

func parseModels(body []byte) ([]string, error) {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("unexpected model list: %w", err)
	}
	ids := make([]string, 0, len(list.Data))
	for _, m := range list.Data {
		if id := strings.TrimPrefix(m.ID, "models/"); id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func openRouterModels(ctx context.Context, p Provider) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return parseModels(body)
}

// SaveKey checks key against the provider and saves it when it works,
// returning the models it can use.
func SaveKey(ctx context.Context, p Provider, key string) ([]string, error) {
	key = strings.TrimSpace(key)
	if p.Kind != KindKey {
		return nil, fmt.Errorf("%s signs in, it takes no key", p.Name)
	}
	if key == "" {
		return nil, errors.New("paste the key first")
	}
	models, err := Models(ctx, p, key)
	if err != nil {
		return nil, err
	}
	return models, keys.Set(p.KeyEnv, key)
}

// Forget removes a key saved with relay. One in your environment stays.
func Forget(p Provider) error {
	if p.Kind != KindKey {
		return fmt.Errorf("sign out of %s with its own tool", p.Name)
	}
	return keys.Delete(p.KeyEnv)
}

// Agent is the relay agent for model on p, ready to add to a config.
func Agent(ctx context.Context, p Provider, model string) (config.AgentSpec, error) {
	if model == "" {
		model = p.Model
	}
	switch p.Kind {
	case KindPlan:
		return subscription.Agent(ctx, p.ID, model)
	case KindAWS:
		if model == "" {
			return config.AgentSpec{}, errors.New("choose a Bedrock model id")
		}
		return config.AgentSpec{Type: "bedrock", ModelID: model, Region: "us-east-1", Profile: os.Getenv("AWS_PROFILE"),
			AllowShell: true, MaxTurns: 80, TimeoutMinutes: 30}, nil
	}
	if model == "" {
		return config.AgentSpec{}, fmt.Errorf("choose a %s model", p.Name)
	}
	spec := config.AgentSpec{Type: "openai", BaseURL: p.BaseURL, APIKeyEnv: p.KeyEnv, ModelID: model, Provider: p.ID,
		AllowShell: true, MaxTurns: 80, MaxTokens: 8192, TimeoutMinutes: 30}
	if p.ID == "anthropic" {
		spec = config.AgentSpec{Type: "anthropic", ModelID: model, AllowShell: true, MaxTurns: 80, MaxTokens: 8192, TimeoutMinutes: 30}
	}
	if p.ID == "openai" {
		spec.BaseURL = "" // the default; the key name too
		spec.APIKeyEnv = ""
	}
	return spec, nil
}

// AgentName is the name an agent for p gets in a config.
func AgentName(p Provider) string {
	if p.Kind == KindPlan {
		return p.ID + "-login"
	}
	return p.ID
}

// LoginCommand is the sign-in command for a plan CLI or AWS. For AWS it
// is aws sso login when a profile uses IAM Identity Center, and otherwise
// aws login, which signs in with your AWS console account in the browser
// (AWS CLI 2.32 or later). The first aws login asks for a region in the
// terminal, so the app hands that one to you.
func LoginCommand(p Provider) ([]string, error) {
	switch p.Kind {
	case KindPlan:
		bin, err := subscription.Binary(p.ID)
		if err != nil {
			return nil, err
		}
		if p.ID == "codex" {
			return []string{bin, "login"}, nil
		}
		return []string{bin, "auth", "login"}, nil
	case KindAWS:
		bin, err := exec.LookPath("aws")
		if err != nil {
			return nil, errors.New("install the AWS CLI first (brew install awscli)")
		}
		cfg := awsConfig()
		cmd := []string{bin, "login"}
		if strings.Contains(cfg, "sso_") {
			cmd = []string{bin, "sso", "login"}
		}
		if prof := os.Getenv("AWS_PROFILE"); prof != "" {
			cmd = append(cmd, "--profile", prof)
		}
		return cmd, nil
	}
	return nil, fmt.Errorf("%s takes an API key, not a sign-in", p.Name)
}

// NeedsTerminal reports whether a sign-in command asks questions first, so
// the app cannot run it for you: aws login before any region is set.
func NeedsTerminal(cmd []string) bool {
	if len(cmd) < 2 || filepath.Base(cmd[0]) != "aws" || cmd[1] != "login" {
		return false
	}
	return os.Getenv("AWS_REGION") == "" && os.Getenv("AWS_DEFAULT_REGION") == "" && !strings.Contains(awsConfig(), "region")
}

// awsConfig is the text of the AWS CLI's config file, or "".
func awsConfig() string {
	path := os.Getenv("AWS_CONFIG_FILE")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		path = filepath.Join(home, ".aws", "config")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}
