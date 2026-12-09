-- Retention/audit (orgId, createdAt) spine; mirrors
-- api/runtimes/express/migrations/202612060000010_add_retention_time_indexes.ts.
ALTER TABLE logs ADD INDEX idx_org_created (orgId, createdAt), ALGORITHM=INPLACE, LOCK=NONE;
ALTER TABLE transaction_ids ADD INDEX idx_org_created (orgId, createdAt), ALGORITHM=INPLACE, LOCK=NONE;
ALTER TABLE transaction_ids_by_target_id ADD INDEX idx_org_created (orgId, createdAt), ALGORITHM=INPLACE, LOCK=NONE;
