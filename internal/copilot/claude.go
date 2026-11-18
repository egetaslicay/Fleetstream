package copilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Draft is the structured write-up a summarizer returns.
type Draft struct {
	Headline         string   `json:"headline"`
	Summary          string   `json:"summary"`
	Severity         string   `json:"severity"`
	Actions          []string `json:"actions"`
	SuggestedVehicle string   `json:"suggested_vehicle"`
}

type Summarizer interface {
	Name() string
	Summarize(ctx context.Context, ic IncidentContext) (Draft, error)
}

const systemPrompt = `You are the remote operations copilot for an autonomous robotaxi fleet in Austin, TX.
You get one fleet alert plus a JSON snapshot of the relevant vehicle, ride, nearby idle vehicles and recent alerts.
Write a short incident note for a human remote operator:
- headline: under 10 words.
- summary: 1-2 sentences on what happened and why it matters. Rider safety comes first.
- severity: one of "critical", "warning", "info".
- actions: 2-4 concrete next steps, most urgent first.
- suggested_vehicle: a replacement vehicle ID taken only from nearby_idle_vehicles, or "" if none fits or none is needed.
Use only facts present in the snapshot. Never invent vehicle IDs, locations or causes.`

// Claude summarizes incidents with the Claude API using structured outputs.
type Claude struct {
	Client *anthropic.Client
	Model  string
}

func (c *Claude) Name() string { return "claude" }

func (c *Claude) Summarize(ctx context.Context, ic IncidentContext) (Draft, error) {
	snapshot, err := json.MarshalIndent(ic, "", "  ")
	if err != nil {
		return Draft{}, err
	}
	msg, err := c.Client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(c.Model),
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("Alert snapshot:\n" + string(snapshot))),
		},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortLow, // short, latency-sensitive write-ups
			Format: anthropic.BetaJSONOutputFormatParam{Schema: &Draft{}},
		},
		// Re-serve on a fallback model if a safety classifier declines.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return Draft{}, fmt.Errorf("claude api %d: %w", apiErr.StatusCode, err)
		}
		return Draft{}, err
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return Draft{}, errors.New("claude declined the request")
	}
	var d Draft
	if err := msg.ParseOutput(&d); err != nil {
		return Draft{}, fmt.Errorf("parse structured output: %w", err)
	}
	return d, nil
}
