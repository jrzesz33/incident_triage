package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	// GenAI
	GoogleAPIKey string // Google AI Studio key (dev); omit for Vertex AI ADC (prod)
	GeminiModel  string // default: gemini-2.5-flash

	// GCP (Vertex AI — production)
	GoogleCloudProject  string
	GoogleCloudLocation string

	// Database
	DBHost     string
	DBPort     string
	DBName     string
	DBUser     string
	DBPassword string

	// Stream source
	StreamSource        string // "csv" or "http"
	CSVPath             string
	IncidentStreamURL   string
	IncidentStreamToken string

	// Pipeline
	WorkerCount int
}

// Load reads configuration from environment variables. Required fields return an
// error if missing; optional fields fall back to defaults.
func Load() (*Config, error) {
	cfg := &Config{
		GoogleAPIKey:        os.Getenv("GOOGLE_API_KEY"),
		GeminiModel:         getEnvOrDefault("GEMINI_MODEL", "gemini-2.5-flash"),
		GoogleCloudProject:  os.Getenv("GOOGLE_CLOUD_PROJECT"),
		GoogleCloudLocation: os.Getenv("GOOGLE_CLOUD_LOCATION"),
		DBHost:              os.Getenv("DB_HOST"),
		DBPort:              getEnvOrDefault("DB_PORT", "5432"),
		DBName:              os.Getenv("DB_NAME"),
		DBUser:              os.Getenv("DB_USER"),
		DBPassword:          os.Getenv("DB_PASSWORD"),
		StreamSource:        getEnvOrDefault("STREAM_SOURCE", "http"),
		CSVPath:             os.Getenv("CSV_PATH"),
		IncidentStreamURL:   os.Getenv("INCIDENT_STREAM_URL"),
		IncidentStreamToken: os.Getenv("INCIDENT_STREAM_TOKEN"),
	}

	workers, err := strconv.Atoi(getEnvOrDefault("WORKER_COUNT", "5"))
	if err != nil {
		return nil, fmt.Errorf("invalid WORKER_COUNT: %w", err)
	}
	cfg.WorkerCount = workers

	return cfg, nil
}

// DSN returns a PostgreSQL connection string.
func (c *Config) DSN() string {
	strOut := fmt.Sprintf("host=%s port=%s dbname=%s user=%s password=%s sslmode=disable",
		c.DBHost, c.DBPort, c.DBName, c.DBUser, c.DBPassword)
	fmt.Println(strOut)
	return strOut
}

func getEnvOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
