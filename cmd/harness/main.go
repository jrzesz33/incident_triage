package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/incident-triage/incident_triage/internal/classifier"
	"github.com/incident-triage/incident_triage/internal/config"
	"github.com/incident-triage/incident_triage/internal/domain"
	"github.com/incident-triage/incident_triage/internal/recommender"
	"github.com/incident-triage/incident_triage/internal/stream"
)

type result struct {
	ticket domain.Ticket
	rec    *domain.Recommendation
	err    error
}

func main() {
	csvPath := flag.String("csv", "./testharness/mock_incidents.csv", "path to the mock incidents CSV file")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx := context.Background()

	clf, err := classifier.NewADKClassifier(ctx, cfg.GoogleAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Fatalf("classifier init: %v", err)
	}

	rec, err := recommender.NewADKRecommender(ctx, cfg.GoogleAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Fatalf("recommender init: %v", err)
	}

	reader := &stream.CSVReader{Path: *csvPath}
	tickets, streamErrs := reader.Read(ctx)

	var results []result
	counts := map[string]int{"cpu": 0, "memory": 0, "storage": 0, "skipped": 0, "error": 0}

	for t := range tickets {
		classified, err := clf.Classify(ctx, t)
		if err != nil {
			results = append(results, result{ticket: t, err: fmt.Errorf("classify: %w", err)})
			counts["error"]++
			continue
		}

		if classified.AlertType == "" {
			results = append(results, result{ticket: t})
			counts["skipped"]++
			continue
		}

		recommendation, err := rec.Recommend(ctx, classified)
		if err != nil {
			results = append(results, result{ticket: t, err: fmt.Errorf("recommend: %w", err)})
			counts["error"]++
			continue
		}

		counts[classified.AlertType]++
		results = append(results, result{ticket: t, rec: &recommendation})
	}

	// Drain stream errors.
	for err := range streamErrs {
		log.Printf("stream error: %v", err)
	}

	printReport(results, counts)
}

func printReport(results []result, counts map[string]int) {
	total := 0
	for _, v := range counts {
		total += v
	}

	fmt.Println()
	fmt.Println("╔══════════════════════════════════════════════════════════════╗")
	fmt.Println("║          Incident Triage — Test Harness Report               ║")
	fmt.Println("╚══════════════════════════════════════════════════════════════╝")
	fmt.Println()

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  Total tickets processed\t%d\n", total)
	fmt.Fprintf(tw, "  ├─ CPU alerts\t%d\n", counts["cpu"])
	fmt.Fprintf(tw, "  ├─ Memory alerts\t%d\n", counts["memory"])
	fmt.Fprintf(tw, "  ├─ Storage alerts\t%d\n", counts["storage"])
	fmt.Fprintf(tw, "  ├─ Not matched (skipped)\t%d\n", counts["skipped"])
	fmt.Fprintf(tw, "  └─ Errors\t%d\n", counts["error"])
	tw.Flush()

	fmt.Println()
	fmt.Println("──────────────────────────────────────────────────────────────")
	fmt.Println("  Ticket Details")
	fmt.Println("──────────────────────────────────────────────────────────────")

	for _, r := range results {
		fmt.Println()

		switch {
		case r.err != nil:
			fmt.Printf("  [%s] ERROR\n", r.ticket.Number)
			fmt.Printf("  Description : %s\n", r.ticket.ShortDescription)
			fmt.Printf("  Error       : %v\n", r.err)

		case r.rec == nil:
			fmt.Printf("  [%s] — skipped (no threshold alert match)\n", r.ticket.Number)
			fmt.Printf("  Description : %s\n", r.ticket.ShortDescription)

		default:
			fmt.Printf("  [%s] %s\n", r.rec.TicketID, strings.ToUpper(r.rec.AlertType))
			fmt.Printf("  Description : %s\n", r.rec.ShortDescription)
			fmt.Printf("  Rec'n       : %s\n", wordWrap(r.rec.Recommendation, 70, "                "))
		}
	}

	fmt.Println()
	fmt.Println("──────────────────────────────────────────────────────────────")

	// Validation summary.
	expected := map[string]int{"cpu": 14, "memory": 14, "storage": 13, "skipped": 9}
	allPass := true
	fmt.Println()
	fmt.Println("  Validation")
	vw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, cat := range []string{"cpu", "memory", "storage", "skipped"} {
		exp := expected[cat]
		got := counts[cat]
		status := "PASS"
		if got != exp {
			status = fmt.Sprintf("FAIL (expected %d, got %d)", exp, got)
			allPass = false
		}
		fmt.Fprintf(vw, "  %-10s\t%s\n", cat+":", status)
	}
	vw.Flush()
	fmt.Println()

	if allPass && counts["error"] == 0 {
		fmt.Println("  ✓ All validation checks passed")
	} else {
		fmt.Println("  ✗ Validation failed — review results above")
	}
	fmt.Println()
}

// wordWrap wraps text at maxWidth characters, indenting continuation lines.
func wordWrap(text string, maxWidth int, indent string) string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return ""
	}

	var lines []string
	line := words[0]
	for _, w := range words[1:] {
		if len(line)+1+len(w) > maxWidth {
			lines = append(lines, line)
			line = w
		} else {
			line += " " + w
		}
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n"+indent)
}
