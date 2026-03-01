package recommender

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	"google.golang.org/adk/model/gemini"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"

	"github.com/incident-triage/incident_triage/internal/domain"
)

const recommenderInstruction = `
You are an experienced IT operations engineer specialising in infrastructure incidents.
You will receive an incident alert category and its short_description.

Provide a concise, actionable remediation recommendation of 2-4 sentences covering:
1. Immediate triage steps the on-call engineer should take first
2. The most common root causes to investigate
3. A preventive measure to reduce recurrence

Respond with ONLY this JSON — no additional text:
{"recommendation": "<your recommendation>"}
`

type recommendResponse struct {
	Recommendation string `json:"recommendation"`
}

// ADKRecommender generates remediation recommendations using a Google ADK
// llmagent backed by Gemini.
type ADKRecommender struct {
	runner     *runner.Runner
	appName    string
	sessionSvc session.Service
}

// NewADKRecommender creates and wires an ADK recommender agent.
func NewADKRecommender(ctx context.Context, apiKey, modelName string) (*ADKRecommender, error) {
	model, err := gemini.NewModel(ctx, modelName, &genai.ClientConfig{
		APIKey: apiKey,
	})
	if err != nil {
		return nil, fmt.Errorf("recommender: create model: %w", err)
	}

	a, err := llmagent.New(llmagent.Config{
		Name:        "incident_recommender",
		Description: "Generates remediation recommendations for classified incident alerts.",
		Model:       model,
		Instruction: recommenderInstruction,
		GenerateContentConfig: &genai.GenerateContentConfig{
			ResponseMIMEType: "application/json",
			ResponseSchema: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"recommendation": {Type: genai.TypeString},
				},
				Required: []string{"recommendation"},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("recommender: create agent: %w", err)
	}

	sessionSvc := session.InMemoryService()
	appName := "incident_triage_recommender"

	r, err := runner.New(runner.Config{
		AppName:        appName,
		Agent:          a,
		SessionService: sessionSvc,
	})
	if err != nil {
		return nil, fmt.Errorf("recommender: create runner: %w", err)
	}

	return &ADKRecommender{
		runner:     r,
		appName:    appName,
		sessionSvc: sessionSvc,
	}, nil
}

// Recommend sends the classified ticket to the Gemini agent and returns a
// Recommendation with the generated remediation text.
func (r *ADKRecommender) Recommend(ctx context.Context, t domain.ClassifiedTicket) (domain.Recommendation, error) {
	userID := "recommender"
	sessionID := fmt.Sprintf("recommend-%s", t.Number)

	_, err := r.sessionSvc.Create(ctx, &session.CreateRequest{
		AppName:   r.appName,
		UserID:    userID,
		SessionID: sessionID,
	})
	if err != nil {
		return domain.Recommendation{}, fmt.Errorf("recommender: create session: %w", err)
	}

	prompt := fmt.Sprintf("Alert Type: %s\nDescription: %s", t.AlertType, t.ShortDescription)
	msg := &genai.Content{
		Role: "user",
		Parts: []*genai.Part{
			{Text: prompt},
		},
	}

	var recText string
	for event, err := range r.runner.Run(ctx, userID, sessionID, msg, agent.RunConfig{}) {
		if err != nil {
			return domain.Recommendation{}, fmt.Errorf("recommender: run: %w", err)
		}
		if !event.IsFinalResponse() {
			continue
		}
		if event.Content == nil || len(event.Content.Parts) == 0 {
			break
		}

		raw := event.Content.Parts[0].Text
		var resp recommendResponse
		if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &resp); err != nil {
			return domain.Recommendation{}, fmt.Errorf("recommender: parse response %q: %w", raw, err)
		}
		recText = strings.TrimSpace(resp.Recommendation)
	}

	if recText == "" {
		return domain.Recommendation{}, fmt.Errorf("recommender: empty recommendation for %s", t.Number)
	}

	return domain.Recommendation{
		TicketID:         t.Number,
		ShortDescription: t.ShortDescription,
		AlertType:        t.AlertType,
		Recommendation:   recText,
		CreatedAt:        time.Now().UTC(),
	}, nil
}
