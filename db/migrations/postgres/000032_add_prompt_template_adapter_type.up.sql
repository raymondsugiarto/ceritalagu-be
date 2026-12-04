-- adapter_type: which lyrics & style AI a prompt version is written for (minimax_text, gemini_text,
-- lyria_song). Each adapter type has its own active version, so a text model that returns JSON and
-- Lyria, which writes and sings the song in one call, can be tuned apart. NULL or '' (every older row)
-- is the general version, used by text adapters that have no active version of their own.
ALTER TABLE prompt_template
    ADD COLUMN IF NOT EXISTS adapter_type VARCHAR(50);
