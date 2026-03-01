package recommender

import (
	"context"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// Recommender generates a remediation recommendation for a classified ticket.
type Recommender interface {
	Recommend(ctx context.Context, t domain.ClassifiedTicket) (domain.Recommendation, error)
}
