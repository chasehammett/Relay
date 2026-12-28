// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package factory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/chasehammett/relay/internal/config"
	"github.com/chasehammett/relay/internal/workspace"
)

// Brief is the task and the operator's definition of done.
type Brief struct {
	Task       string `json:"task"`
	Acceptance string `json:"acceptance"`
}

// DispatchStage is a step in the saved workflow the item will enter.
type DispatchStage struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	OnFail string `json:"on_fail,omitempty"`
}

// DispatchPlan is the reviewable, model-free preview of a Line handoff.
type DispatchPlan struct {
	Brief
	ID     string          `json:"id"`
	Title  string          `json:"title"`
	Base   string          `json:"base"`
	Stages []DispatchStage `json:"stages"`
}

// DraftPlan previews the current revision and workflow without admitting work.
func (f *Foreman) DraftPlan(ctx context.Context, brief Brief) (DispatchPlan, error) {
	return f.draftPlan(ctx, brief, f.config())
}

func (f *Foreman) draftPlan(ctx context.Context, brief Brief, cfg *config.Config) (DispatchPlan, error) {
	brief.Task, brief.Acceptance = strings.TrimSpace(brief.Task), strings.TrimSpace(brief.Acceptance)
	if brief.Task == "" || utf8.RuneCountInString(brief.Task) > 4000 || utf8.RuneCountInString(brief.Acceptance) > 2000 {
		return DispatchPlan{}, errors.New("enter a task of up to 4,000 characters and acceptance criteria of up to 2,000")
	}
	base, err := workspace.Head(ctx, f.Repo)
	if err != nil {
		return DispatchPlan{}, err
	}
	title, _, _ := strings.Cut(brief.Task, "\n")
	chars := []rune(strings.TrimSpace(title))
	if len(chars) > 96 {
		title = string(chars[:96]) + "…"
	}
	plan := DispatchPlan{Brief: brief, Title: title, Base: base}
	for _, stage := range cfg.Factory.Stages {
		plan.Stages = append(plan.Stages, DispatchStage{stage.Name, stage.Kind, stage.OnFail})
	}
	body, err := json.Marshal(struct {
		Plan    DispatchPlan
		Factory *config.Factory
		Roles   config.Roles
	}{plan, cfg.Factory, cfg.Roles})
	if err != nil {
		return DispatchPlan{}, err
	}
	sum := sha256.Sum256(body)
	plan.ID = hex.EncodeToString(sum[:])
	return plan, nil
}

// Dispatch admits the exact reviewed brief. A retried request returns the
// already-queued item instead of creating a second one.
func (f *Foreman) Dispatch(ctx context.Context, id string, brief Brief) (*Item, error) {
	f.flow.Lock()
	it, created, err := f.dispatchLocked(ctx, id, brief)
	f.flow.Unlock()
	if created {
		f.vaultItem(it)
		f.Wake()
	}
	return it, err
}

func (f *Foreman) dispatchLocked(ctx context.Context, id string, brief Brief) (*Item, bool, error) {
	plan, err := f.draftPlan(ctx, brief, f.config())
	if err != nil {
		return nil, false, err
	}
	if plan.ID != id {
		return nil, false, errors.New("the draft, revision, or workflow changed; review a new plan before sending")
	}
	if plan.Acceptance == "" {
		return nil, false, errors.New("describe what proves the task is done before sending")
	}
	for _, it := range f.Store.List() {
		if it.PlanID == id {
			return it, false, nil
		}
	}
	desc := plan.Task + "\n\nAcceptance criteria\n\n" + plan.Acceptance
	it, err := f.Store.add(plan.Title, desc, plan.Stages[0].Name, plan.Base, plan.ID, nil)
	return it, err == nil, err
}
