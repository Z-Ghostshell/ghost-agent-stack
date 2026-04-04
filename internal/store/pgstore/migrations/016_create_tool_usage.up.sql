CREATE TABLE tool_usage_daily (
    tool_name    TEXT NOT NULL,
    day          DATE NOT NULL,
    calls        BIGINT NOT NULL DEFAULT 0,
    output_bytes BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (tool_name, day)
);
CREATE INDEX idx_tool_usage_daily_day ON tool_usage_daily (day);
