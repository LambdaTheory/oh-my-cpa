-- Managed-lending events reuse the Feishu outbox. Their payload is a complete
-- record of what the engine did, so it is stored beside the quota alerts rather
-- than re-derived from a later reading.
ALTER TABLE feishu_notifications ADD COLUMN lending_json TEXT NOT NULL DEFAULT '[]';
