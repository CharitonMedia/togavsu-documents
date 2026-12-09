-- Template questions (PRD 12.6). A template or a package carries its own questions,
-- kept here as their definitions only: name, type, label, help, required, choices, an
-- optional condition and a repeating group's row questions. Answers are used for one
-- run and never stored, so no table holds them.
CREATE TABLE template_questions (
  template_id TEXT PRIMARY KEY REFERENCES templates (id) ON DELETE CASCADE,
  questions JSONB NOT NULL DEFAULT '[]',
  updated_at BIGINT NOT NULL
);

CREATE TABLE package_questions (
  package_id TEXT PRIMARY KEY REFERENCES packages (id) ON DELETE CASCADE,
  questions JSONB NOT NULL DEFAULT '[]',
  updated_at BIGINT NOT NULL
);
