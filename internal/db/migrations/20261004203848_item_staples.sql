-- +goose Up
ALTER TABLE item ADD COLUMN is_staple BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE item DROP COLUMN is_staple;
