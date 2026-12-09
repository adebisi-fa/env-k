-- Dead-index cleanup; mirrors
-- api/runtimes/express/migrations/202612060000000_drop_dead_indexes.ts.
ALTER TABLE logs
  DROP INDEX idx_actor,
  DROP INDEX idx_actor_with_ip,
  DROP INDEX idx_device,
  DROP INDEX idx_device_with_ip,
  DROP INDEX idx_base,
  DROP INDEX idx_base_with_ip,
  ALGORITHM=INPLACE, LOCK=NONE;

ALTER TABLE objects
  DROP INDEX idx_ts,
  DROP INDEX idx_deleted,
  ALGORITHM=INPLACE, LOCK=NONE;
