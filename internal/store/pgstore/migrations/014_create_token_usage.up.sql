CREATE TABLE token_usage_daily (
    agent_id      TEXT NOT NULL,
    provider      TEXT NOT NULL,
    model         TEXT NOT NULL,
    day           DATE NOT NULL,
    input_tokens  BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    calls         BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (agent_id, provider, model, day)
);
CREATE INDEX idx_token_usage_daily_day ON token_usage_daily (day);
