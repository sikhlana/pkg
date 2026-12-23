-- +goose Up
CREATE TABLE outbox (id INTEGER NOT NULL PRIMARY KEY, body VARCHAR(100));

-- +goose Down
DROP TABLE outbox;
