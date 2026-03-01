package store

import (
	"context"
	"database/sql"
	"fmt"

	_ "github.com/lib/pq"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// PostgresStore implements Store using a PostgreSQL database.
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore opens a connection pool to PostgreSQL and verifies
// connectivity with a ping.
func NewPostgresStore(dsn string) (*PostgresStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return &PostgresStore{db: db}, nil
}

// Close releases the underlying connection pool.
func (s *PostgresStore) Close() error {
	return s.db.Close()
}

// Save inserts a Recommendation. If a record for the same ticket_id already
// exists it is updated in place (upsert).
func (s *PostgresStore) Save(ctx context.Context, r domain.Recommendation) error {
	const q = `
		INSERT INTO recommendations (ticket_id, short_description, alert_type, recommendation, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (ticket_id) DO UPDATE
			SET short_description = EXCLUDED.short_description,
			    alert_type        = EXCLUDED.alert_type,
			    recommendation    = EXCLUDED.recommendation,
			    created_at        = EXCLUDED.created_at`

	_, err := s.db.ExecContext(ctx, q,
		r.TicketID,
		r.ShortDescription,
		r.AlertType,
		r.Recommendation,
		r.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("store: save %s: %w", r.TicketID, err)
	}
	return nil
}

// GetByTicketID returns the recommendation for a specific ticket, or nil if
// not found.
func (s *PostgresStore) GetByTicketID(ctx context.Context, ticketID string) (*domain.Recommendation, error) {
	const q = `
		SELECT ticket_id, short_description, alert_type, recommendation, created_at
		FROM   recommendations
		WHERE  ticket_id = $1`

	row := s.db.QueryRowContext(ctx, q, ticketID)
	var r domain.Recommendation
	if err := row.Scan(&r.TicketID, &r.ShortDescription, &r.AlertType, &r.Recommendation, &r.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("store: get %s: %w", ticketID, err)
	}
	return &r, nil
}

// List returns up to limit recommendations ordered by created_at descending,
// skipping the first offset rows.
func (s *PostgresStore) List(ctx context.Context, limit, offset int) ([]domain.Recommendation, error) {
	const q = `
		SELECT ticket_id, short_description, alert_type, recommendation, created_at
		FROM   recommendations
		ORDER BY created_at DESC
		LIMIT  $1 OFFSET $2`

	rows, err := s.db.QueryContext(ctx, q, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: list: %w", err)
	}
	defer rows.Close()

	var results []domain.Recommendation
	for rows.Next() {
		var r domain.Recommendation
		if err := rows.Scan(&r.TicketID, &r.ShortDescription, &r.AlertType, &r.Recommendation, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: list scan: %w", err)
		}
		results = append(results, r)
	}
	return results, rows.Err()
}
