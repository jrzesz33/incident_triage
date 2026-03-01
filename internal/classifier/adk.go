package classifier

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/adk/agent"
	"google.golang.org/adk/agent/llmagent"
	"google.golang.org/adk/model/gemini"
	"google.golang.org/adk/runner"
	"google.golang.org/adk/session"
	"google.golang.org/genai"

	"github.com/incident-triage/incident_triage/internal/domain"
)

const classifierInstruction = `
You are an IT incident classifier. Given the short_description of an incident ticket,
determine whether it represents a threshold alert for one of these categories:

- cpu: CPU utilization, processor load, CPU ready time, iowait, run queue, CPU contention
- memory: RAM, heap, JVM memory, swap, paging, OOM, non-paged pool, huge pages, slab
- storage: disk usage, filesystem capacity, SAN/LUN/volume utilization, datastore, object storage quota

If the description matches one category, respond with ONLY this JSON:
{"alert_type": "<cpu|memory|storage>"}

If it does not match any threshold alert, respond with ONLY:
{"alert_type": ""}

Do not include any explanation. Respond with JSON only.
`

type classifyResponse struct {
	AlertType string `json:"alert_type"`
}

// ADKClassifier classifies tickets using a Google ADK llmagent backed by Gemini.
type ADKClassifier struct {
	runner     *runner.Runner
	appName    string
	sessionSvc session.Service
}

// NewADKClassifier creates and wires an ADK classifier agent.
func NewADKClassifier(ctx context.Context, apiKey, modelName string) (*ADKClassifier, error) {
	model, err := gemini.NewModel(ctx, modelName, &genai.ClientConfig{
		APIKey: apiKey,
	})
	if err != nil {
		return nil, fmt.Errorf("classifier: create model: %w", err)
	}

	a, err := llmagent.New(llmagent.Config{
		Name:        "incident_classifier",
		Description: "Classifies incident short_description as cpu, memory, storage, or empty.",
		Model:       model,
		Instruction: classifierInstruction,
		GenerateContentConfig: &genai.GenerateContentConfig{
			ResponseMIMEType: "application/json",
			ResponseSchema: &genai.Schema{
				Type: genai.TypeObject,
				Properties: map[string]*genai.Schema{
					"alert_type": {Type: genai.TypeString},
				},
				Required: []string{"alert_type"},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("classifier: create agent: %w", err)
	}

	sessionSvc := session.InMemoryService()
	appName := "incident_triage_classifier"

	r, err := runner.New(runner.Config{
		AppName:        appName,
		Agent:          a,
		SessionService: sessionSvc,
	})
	if err != nil {
		return nil, fmt.Errorf("classifier: create runner: %w", err)
	}

	return &ADKClassifier{
		runner:     r,
		appName:    appName,
		sessionSvc: sessionSvc,
	}, nil
}

// Classify sends the ticket's ShortDescription to the Gemini agent and returns
// a ClassifiedTicket. AlertType is "" if no threshold alert category matches.
func (c *ADKClassifier) Classify(ctx context.Context, t domain.Ticket) (domain.ClassifiedTicket, error) {
	userID := "classifier"
	sessionID := fmt.Sprintf("classify-%s", t.Number)

	_, err := c.sessionSvc.Create(ctx, &session.CreateRequest{
		AppName:   c.appName,
		UserID:    userID,
		SessionID: sessionID,
	})
	if err != nil {
		return domain.ClassifiedTicket{}, fmt.Errorf("classifier: create session: %w", err)
	}

	msg := &genai.Content{
		Role: "user",
		Parts: []*genai.Part{
			{Text: t.ShortDescription},
		},
	}

	var alertType string
	for event, err := range c.runner.Run(ctx, userID, sessionID, msg, agent.RunConfig{}) {
		if err != nil {
			return domain.ClassifiedTicket{}, fmt.Errorf("classifier: run: %w", err)
		}
		if !event.IsFinalResponse() {
			continue
		}
		if event.Content == nil || len(event.Content.Parts) == 0 {
			break
		}

		raw := event.Content.Parts[0].Text
		var resp classifyResponse
		if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &resp); err != nil {
			return domain.ClassifiedTicket{}, fmt.Errorf("classifier: parse response %q: %w", raw, err)
		}
		alertType = strings.ToLower(strings.TrimSpace(resp.AlertType))
		// Validate against known categories.
		switch alertType {
		case "cpu", "memory", "storage":
			// valid
		default:
			alertType = ""
		}
	}

	return domain.ClassifiedTicket{
		Ticket:    t,
		AlertType: alertType,
	}, nil
}
