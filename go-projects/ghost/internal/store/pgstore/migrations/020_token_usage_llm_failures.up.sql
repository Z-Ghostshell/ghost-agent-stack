ALTER TABLE token_usage_daily ADD COLUMN llm_failures BIGINT NOT NULL DEFAULT 0;
