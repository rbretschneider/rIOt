ALTER TABLE devices
    ADD COLUMN self_update        TEXT NOT NULL DEFAULT '' CHECK (self_update IN ('', 'yes', 'no')),
    ADD COLUMN self_update_reason TEXT NOT NULL DEFAULT '';
