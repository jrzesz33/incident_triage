CREATE INDEX IF NOT EXISTS idx_recommendations_alert_type  ON recommendations (alert_type);
CREATE INDEX IF NOT EXISTS idx_recommendations_created_at  ON recommendations (created_at DESC);
