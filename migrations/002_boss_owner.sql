ALTER TABLE boss_list ADD COLUMN owner_id INT UNSIGNED NOT NULL DEFAULT 0,
 ADD KEY owner_boss (owner_id, boss_id);
