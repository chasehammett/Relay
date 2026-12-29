// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

package pipeline

// OpenTelemetry spans for agent calls, following the GenAI agent conventions.

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/chasehammett/relay/internal/agent"
	"github.com/chasehammett/relay/internal/redact"
	"github.com/chasehammett/relay/internal/telemetry"
)

func startAgentSpan(ctx context.Context, a agent.Agent, c callInfo) (context.Context, trace.Span) {
	ctx, span := telemetry.Tracer().Start(ctx, telemetry.OpInvokeAgent+" "+a.Name(), trace.WithAttributes(
		telemetry.OperationName.String(telemetry.OpInvokeAgent),
		telemetry.AgentName.String(a.Name()),
		telemetry.Role.String(c.role),
		telemetry.Attempt.Int(c.attempt),
		attribute.Int("relay.call.try", c.try)))
	if c.task != "" {
		span.SetAttributes(telemetry.TaskID.String(c.task))
	}
	if c.fallbackFor != "" {
		span.SetAttributes(attribute.String("relay.fallback_for", c.fallbackFor))
	}
	if d, ok := a.(agent.Describer); ok {
		if v := d.Provider(); v != "" {
			span.SetAttributes(telemetry.ProviderName.String(v))
		}
		if v := d.Model(); v != "" {
			span.SetAttributes(telemetry.RequestModel.String(v))
		}
	}
	return ctx, span
}

// harnessTrace retains tool names and outcomes, never arguments, paths or output.
func (p *Pipeline) harnessTrace(span trace.Span, c callInfo) func(agent.HarnessEvent) {
	if !span.IsRecording() && p.OnTrace == nil {
		return nil
	}
	return func(e agent.HarnessEvent) {
		if p.OnTrace != nil {
			p.OnTrace(c.role, c.task, e)
		}
		if e.Kind == "tool" {
			attrs := []attribute.KeyValue{attribute.String("relay.tool.name", e.Tool), attribute.Bool("relay.tool.error", e.Err)}
			if e.Err {
				attrs = append(attrs, attribute.String("relay.tool.detail", redact.String(e.Detail)))
			}
			span.AddEvent("relay.harness.tool", trace.WithAttributes(attrs...))
		}
	}
}

func endAgentSpan(span trace.Span, res agent.Result, err error) {
	if res.InputTokens > 0 || res.OutputTokens > 0 {
		span.SetAttributes(telemetry.InputTokens.Int64(res.InputTokens), telemetry.OutputTokens.Int64(res.OutputTokens))
	}
	span.SetAttributes(telemetry.CostUSD.Float64(res.CostUSD))
	if h := res.Harness; h != nil {
		span.SetAttributes(
			attribute.Int("relay.harness.turns", h.Turns),
			attribute.Int("relay.harness.tool_calls", h.ToolCalls),
			attribute.Int("relay.harness.tool_errors", h.ToolErrors),
			attribute.Int("relay.harness.edits", h.Edits),
			attribute.Int("relay.harness.repairs_requested", h.Unparsed),
		)
	}
	if err != nil {
		kind := "agent_error"
		switch {
		case errors.Is(err, agent.ErrTurnLimit):
			kind = "turn_limit"
		case errors.Is(err, agent.ErrToolArguments):
			kind = "tool_arguments"
		case errors.Is(err, agent.ErrTimeout):
			kind = "timeout"
		}
		span.SetAttributes(telemetry.ErrorType.String(kind))
		span.SetStatus(codes.Error, redact.String(firstLine(err.Error())))
	}
	span.End()
}
