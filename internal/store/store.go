package store

import (
	"context"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// Store persists and retrieves Recommendation records.
type Store interface {
	Save(ctx context.Context, r domain.Recommendation) error
	GetByTicketID(ctx context.Context, ticketID string) (*domain.Recommendation, error)
	List(ctx context.Context, limit, offset int) ([]domain.Recommendation, error)
}
