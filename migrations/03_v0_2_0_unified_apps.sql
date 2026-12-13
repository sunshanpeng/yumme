-- Yumme v0.2.0 unified application model incremental migration (Goose version 3).
-- Scope:
--   1. Drop the standalone managed_databases table; managed databases become
--      regular applications with deploy_mode = 'TEMPLATE'.
--   2. Extend applications with deploy_mode ('SOURCE' | 'IMAGE' | 'TEMPLATE',
--      default 'SOURCE') and template_id (non-empty exactly when deploy_mode
--      is 'TEMPLATE').
--   3. Widen application_placements.runtime_type to also allow 'TCP'
--      (ClusterIP service without a public default domain).
-- Conventions follow the frozen v0.1.0 baseline (migrations/01_init.sql):
-- BIGINT identity primary keys, TEXT + CHECK instead of VARCHAR, TIMESTAMPTZ
-- timestamps, zero database foreign keys (associations are validated by the
-- application layer), forward-only migrations (Down is structural demonstration).

-- +goose Up

-- 1. Remove the standalone managed databases table.
DROP INDEX IF EXISTS managed_databases_workspace_created_idx;
DROP TABLE IF EXISTS managed_databases;

-- 2. Unified application model: SOURCE (source build), IMAGE (direct image
-- pull) or TEMPLATE (catalog template). template_id must be non-empty exactly
-- when deploy_mode is 'TEMPLATE'.
ALTER TABLE applications
    ADD COLUMN deploy_mode TEXT NOT NULL DEFAULT 'SOURCE',
    ADD COLUMN template_id TEXT NOT NULL DEFAULT '';
ALTER TABLE applications
    ADD CONSTRAINT applications_deploy_mode_check CHECK (deploy_mode = ANY (ARRAY['SOURCE'::text, 'IMAGE'::text, 'TEMPLATE'::text])),
    ADD CONSTRAINT applications_template_id_check CHECK ((char_length(template_id) <= 64) AND (((deploy_mode = 'TEMPLATE'::text) AND (template_id <> ''::text)) OR ((deploy_mode <> 'TEMPLATE'::text) AND (template_id = ''::text))));

-- 3. TCP runtime placements: ClusterIP service with no public default domain
-- (application_placements_check still forces default_domain = '' for every
-- non-HTTP runtime type).
ALTER TABLE application_placements DROP CONSTRAINT application_placements_runtime_type_check;
ALTER TABLE application_placements
    ADD CONSTRAINT application_placements_runtime_type_check CHECK (runtime_type = ANY (ARRAY['HTTP'::text, 'TCP'::text, 'WORKER'::text]));

-- +goose Down

-- Structural demonstration only; existing rows cannot be mapped back to
-- standalone managed_databases rows (forward migrations only in dev).

ALTER TABLE applications DROP CONSTRAINT applications_template_id_check;
ALTER TABLE applications DROP CONSTRAINT applications_deploy_mode_check;
ALTER TABLE applications DROP COLUMN template_id;
ALTER TABLE applications DROP COLUMN deploy_mode;

ALTER TABLE application_placements DROP CONSTRAINT application_placements_runtime_type_check;
ALTER TABLE application_placements
    ADD CONSTRAINT application_placements_runtime_type_check CHECK ((runtime_type = ANY (ARRAY['HTTP'::text, 'WORKER'::text])));
