-- A template no longer carries a firm-only mark. Since the core's Share with Client
-- switch alone decides what a client sees, a generated draft is published unshared and
-- staff share it from the file's page. Templates that had the mark keep everything
-- else, and files already generated keep what the core holds for them.
ALTER TABLE templates DROP COLUMN attorney_only;
