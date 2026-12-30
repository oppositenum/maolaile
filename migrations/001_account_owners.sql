-- Run once with the prior service stopped. Unassigned legacy accounts remain
-- invisible until verified through login or addition. No default admin.
ALTER TABLE tokens
  ADD COLUMN owner_id INT UNSIGNED NOT NULL DEFAULT 0,
  ADD KEY owner_accounts (owner_id, id);
ALTER TABLE tokens ALTER COLUMN owner_id DROP DEFAULT;
ALTER TABLE config
  ADD COLUMN owner_id INT UNSIGNED NOT NULL DEFAULT 0,
  DROP INDEX conf_key,
  ADD UNIQUE KEY owner_conf_key (owner_id, conf_key);
