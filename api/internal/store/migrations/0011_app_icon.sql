-- The app's icon, taken from the repository's favicon at each build and
-- served by the control plane, so gated apps and job apps have one too.
ALTER TABLE apps ADD COLUMN icon BYTEA, ADD COLUMN icon_type TEXT NOT NULL DEFAULT '';
