-- Requests another module made through documents.generate.v1, so a repeat of a request
-- never makes a second document: each row ties a consumer's request_id to the one run
-- made for it. It holds ids only. The values sent with a request are never stored.
CREATE TABLE contract_requests (
  consumer TEXT NOT NULL,
  request_id TEXT NOT NULL,
  run_id TEXT NOT NULL,
  matter_id TEXT NOT NULL,
  template_id TEXT NOT NULL,
  created_at BIGINT NOT NULL,
  PRIMARY KEY (consumer, request_id)
);
