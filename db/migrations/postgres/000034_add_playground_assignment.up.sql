ALTER TABLE playground_song ADD COLUMN assigned_user_id VARCHAR(36);
ALTER TABLE playground_song ADD COLUMN assigned_song_id VARCHAR(36);
ALTER TABLE playground_song ADD COLUMN assigned_at TIMESTAMPTZ;
