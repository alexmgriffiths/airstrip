-- Which settings the repository's settings file ({platform}.json) manages: re-applied on every
-- deployment, so the UI can say "edit the file, not this field".
ALTER TABLE apps ADD COLUMN config_managed TEXT[] NOT NULL DEFAULT '{}';
