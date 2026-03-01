package stream

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/incident-triage/incident_triage/internal/domain"
)

const csvTimeLayout = "2006-01-02 15:04:05"

// CSVReader reads incident tickets from a CSV file.
// Expected columns (with header row):
//
//	number, short_description, opened_at, assignment_group, source
type CSVReader struct {
	Path string
}

// Read opens the CSV file and streams tickets row by row.
func (r *CSVReader) Read(ctx context.Context) (<-chan domain.Ticket, <-chan error) {
	tickets := make(chan domain.Ticket)
	errs := make(chan error, 1)

	go func() {
		defer close(tickets)
		defer close(errs)

		f, err := os.Open(r.Path)
		if err != nil {
			errs <- fmt.Errorf("csv open: %w", err)
			return
		}
		defer f.Close()

		cr := csv.NewReader(f)

		// Skip header row.
		if _, err := cr.Read(); err != nil {
			errs <- fmt.Errorf("csv header: %w", err)
			return
		}

		for {
			if ctx.Err() != nil {
				return
			}

			row, err := cr.Read()
			if err == io.EOF {
				return
			}
			if err != nil {
				errs <- fmt.Errorf("csv read: %w", err)
				return
			}
			if len(row) < 5 {
				errs <- fmt.Errorf("csv row too short: %v", row)
				return
			}

			openedAt, err := time.Parse(csvTimeLayout, row[2])
			if err != nil {
				errs <- fmt.Errorf("csv parse opened_at %q: %w", row[2], err)
				return
			}

			t := domain.Ticket{
				Number:           row[0],
				ShortDescription: row[1],
				OpenedAt:         openedAt,
				AssignmentGroup:  row[3],
				Source:           row[4],
			}

			select {
			case tickets <- t:
			case <-ctx.Done():
				return
			}
		}
	}()

	return tickets, errs
}
