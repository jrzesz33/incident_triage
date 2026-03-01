package stream

import (
	"context"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// Reader is the source-agnostic interface for reading incident tickets.
// Implementations send tickets on the returned channel until the source is
// exhausted or the context is cancelled. Errors are sent on the error channel.
// Both channels are closed when the reader finishes.
type Reader interface {
	Read(ctx context.Context) (<-chan domain.Ticket, <-chan error)
}
