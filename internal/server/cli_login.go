// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/subscription"
)

func cliLoginProfile(name string) (config.AgentSpec, []string, error) {
	return subscription.Profile(name, "")
}

func cliLoginBinary(name string) (string, error) { return subscription.Binary(name) }

func subscribedCLI(ctx context.Context, name string, args []string, spec config.AgentSpec) error {
	return subscription.SignedIn(ctx, name, spec.Command[0], args, spec.Env)
}

func (s *Server) addCLILogin(w http.ResponseWriter, r *http.Request) {
	if !localPanelCaller(r) {
		fail(w, http.StatusForbidden, errors.New("open the local Relay panel to use a CLI login"))
		return
	}
	name := r.PathValue("name")
	spec, args, err := cliLoginProfile(name)
	if err == nil {
		spec.Command[0], err = cliLoginBinary(name)
	}
	if err == nil {
		err = subscribedCLI(r.Context(), name, args, spec)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.respondConfig(w, func(raw map[string]json.RawMessage) error {
		agents := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw["agents"], &agents); err != nil {
			return err
		}
		id := name + "-login"
		if _, exists := agents[id]; exists {
			return fmt.Errorf("%s is already configured", id)
		}
		body, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		agents[id] = body
		raw["agents"], err = json.Marshal(agents)
		return err
	})
}
