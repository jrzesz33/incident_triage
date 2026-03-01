package classifier

import (
	"context"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// Classifier classifies a Ticket's ShortDescription into an alert category.
// AlertType will be "cpu", "memory", "storage", or "" (no match / discard).
type Classifier interface {
	Classify(ctx context.Context, t domain.Ticket) (domain.ClassifiedTicket, error)
}
