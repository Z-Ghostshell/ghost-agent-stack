-- +goose Up
-- +goose StatementBegin

ALTER TABLE vault_draft_ops
  ADD COLUMN IF NOT EXISTS to_path TEXT;

ALTER TABLE vault_draft_ops
  DROP CONSTRAINT IF EXISTS vault_draft_ops_op_check;

ALTER TABLE vault_draft_ops
  ADD CONSTRAINT vault_draft_ops_op_check
  CHECK (op IN ('create', 'update', 'delete', 'rename'));

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

ALTER TABLE vault_draft_ops
  DROP CONSTRAINT IF EXISTS vault_draft_ops_op_check;

ALTER TABLE vault_draft_ops
  ADD CONSTRAINT vault_draft_ops_op_check
  CHECK (op IN ('create', 'update', 'delete'));

ALTER TABLE vault_draft_ops
  DROP COLUMN IF EXISTS to_path;

-- +goose StatementEnd
