-- Rollback for db/migrations/0052_finding_validations.sql (reverse of each step).
DROP INDEX IF EXISTS idx_finding_validations_finding;
DROP TABLE IF EXISTS finding_validations;
