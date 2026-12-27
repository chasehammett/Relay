// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	offline "github.com/chasehammett/relay/examples/offline-verification"
	"github.com/chasehammett/relay/internal/factory"
	"github.com/chasehammett/relay/internal/redact"
)

type verificationSource struct {
	Revision string `json:"revision"`
	Branch   string `json:"branch"`
	Worker   bool   `json:"worker"`
}

type verificationRequest struct {
	verificationSource
	Kind       string          `json:"kind"`
	Repository string          `json:"repository"`
	Ref        string          `json:"ref"`
	Change     string          `json:"change"`
	Body       json.RawMessage `json:"body"`
}

func localVerification(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback() && localCaller(r) == nil
}

func (s *Server) verificationSource(ctx context.Context, item *factory.Item) verificationSource {
	source := verificationSource{Branch: item.Branch, Worker: runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"}
	if !strings.HasPrefix(item.Branch, "relay/") {
		return source
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "refs/heads/"+item.Branch)
	cmd.Dir = s.F.Repo
	if out, err := cmd.Output(); err == nil {
		source.Revision = strings.TrimSpace(string(out))
	}
	return source
}

func (s *Server) itemVerification(w http.ResponseWriter, r *http.Request) {
	if !localVerification(r) {
		fail(w, http.StatusForbidden, errors.New("use the local Relay panel for verification"))
		return
	}
	item, err := s.F.Store.Get(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	source := s.verificationSource(r.Context(), item)
	if r.Method == http.MethodGet {
		reply(w, source)
		return
	}
	kind := r.PathValue("kind")
	if err := verifyLineAction(kind, item, source); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	body, err := io.ReadAll(r.Body)
	if err != nil || !json.Valid(body) {
		fail(w, http.StatusBadRequest, errors.New("expected a JSON request of at most 512 KiB"))
		return
	}
	if !s.verifyMu.TryLock() {
		fail(w, http.StatusConflict, errors.New("another verification action is in progress"))
		return
	}
	defer s.verifyMu.Unlock()

	result, err := runLineVerification(r.Context(), verificationRequest{
		verificationSource: source, Kind: kind, Repository: s.F.Repo,
		Ref: "refs/heads/" + item.Branch, Change: item.Change, Body: body,
	})
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	reply(w, result)
}

func verifyLineAction(kind string, item *factory.Item, source verificationSource) error {
	if source.Revision == "" {
		return errors.New("this item needs a local Relay branch before it can be verified")
	}
	switch kind {
	case "host":
		if item.Change == "" {
			return errors.New("link a GitHub or GitLab change to this item before importing its evidence")
		}
	case "offline":
		if !source.Worker {
			return errors.New("the offline worker requires Apple Silicon macOS and the dedicated Colima profile")
		}
		if item.Status == factory.Queued || item.Status == factory.Running {
			return errors.New("wait until the item has stopped moving before verifying its branch")
		}
	default:
		return errors.New("unknown verification action")
	}
	return nil
}

func runLineVerification(ctx context.Context, input verificationRequest) (json.RawMessage, error) {
	result, err := offline.Run(ctx, input)
	if err != nil {
		return nil, errors.New(capText(redact.String(err.Error()), 600))
	}
	if input.Kind == "offline" {
		return redactWorkerResult(result)
	}
	return result, nil
}

func redactWorkerResult(out []byte) (json.RawMessage, error) {
	var fields struct {
		ID       string `json:"id"`
		Revision string `json:"revision"`
		Status   string `json:"status"`
		Error    string `json:"error,omitempty"`
		Output   string `json:"output,omitempty"`
		Cleanup  string `json:"cleanup,omitempty"`
	}
	if err := json.Unmarshal(out, &fields); err != nil {
		return nil, err
	}
	fields.Error = capText(redact.String(fields.Error), 600)
	fields.Output = capText(redact.String(fields.Output), 24<<10)
	return json.Marshal(fields)
}
