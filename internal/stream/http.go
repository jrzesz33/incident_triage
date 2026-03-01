package stream

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/incident-triage/incident_triage/internal/domain"
)

// httpTicket is the JSON shape expected from the NDJSON stream endpoint.
type httpTicket struct {
	Number           string `json:"number"`
	ShortDescription string `json:"short_description"`
	OpenedAt         string `json:"opened_at"`
	AssignmentGroup  string `json:"assignment_group"`
	Source           string `json:"source"`
}

const httpTimeLayout = "2006-01-02 15:04:05"

// HTTPStreamReader reads incident tickets from a newline-delimited JSON (NDJSON)
// HTTP endpoint. Each line must be a complete JSON object matching httpTicket.
type HTTPStreamReader struct {
	URL   string
	Token string
}

// Read opens an HTTP GET request to the configured endpoint and streams
// tickets line by line.
func (r *HTTPStreamReader) Read(ctx context.Context) (<-chan domain.Ticket, <-chan error) {
	tickets := make(chan domain.Ticket)
	errs := make(chan error, 1)

	go func() {
		defer close(tickets)
		defer close(errs)

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
		if err != nil {
			errs <- fmt.Errorf("http request build: %w", err)
			return
		}
		if r.Token != "" {
			req.Header.Set("Authorization", "Bearer "+r.Token)
		}
		req.Header.Set("Accept", "application/x-ndjson")

		client := &http.Client{Timeout: 0} // streaming — no timeout
		resp, err := client.Do(req)
		if err != nil {
			errs <- fmt.Errorf("http request: %w", err)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errs <- fmt.Errorf("http stream: unexpected status %d", resp.StatusCode)
			return
		}

		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			if ctx.Err() != nil {
				return
			}

			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}

			var ht httpTicket
			if err := json.Unmarshal(line, &ht); err != nil {
				errs <- fmt.Errorf("http json parse: %w", err)
				return
			}

			openedAt, err := time.Parse(httpTimeLayout, ht.OpenedAt)
			if err != nil {
				errs <- fmt.Errorf("http parse opened_at %q: %w", ht.OpenedAt, err)
				return
			}

			t := domain.Ticket{
				Number:           ht.Number,
				ShortDescription: ht.ShortDescription,
				OpenedAt:         openedAt,
				AssignmentGroup:  ht.AssignmentGroup,
				Source:           ht.Source,
			}

			select {
			case tickets <- t:
			case <-ctx.Done():
				return
			}
		}

		if err := scanner.Err(); err != nil {
			errs <- fmt.Errorf("http stream read: %w", err)
		}
	}()

	return tickets, errs
}
