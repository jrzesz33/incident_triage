package domain

import "time"

// Ticket represents a single incident ticket as it arrives from the stream.
type Ticket struct {
	Number           string
	ShortDescription string
	OpenedAt         time.Time
	AssignmentGroup  string
	Source           string
}

// ClassifiedTicket wraps a Ticket with the alert category determined by the
// classifier. AlertType is one of "cpu", "memory", "storage", or "" (no match).
type ClassifiedTicket struct {
	Ticket
	AlertType string
}

// Recommendation is the final enriched record written to the database.
type Recommendation struct {
	TicketID         string
	ShortDescription string
	AlertType        string // "cpu" | "memory" | "storage"
	Recommendation   string
	CreatedAt        time.Time
}
