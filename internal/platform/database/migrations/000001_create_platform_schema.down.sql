-- Destructive rollback: this removes every object and all data in the cip schema.
-- Execute only after an explicit backup and confirmation that no application data is needed.
DROP SCHEMA IF EXISTS cip CASCADE;
