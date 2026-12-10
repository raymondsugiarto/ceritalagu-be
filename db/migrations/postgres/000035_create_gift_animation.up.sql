CREATE TABLE IF NOT EXISTS gift_animation (
    id          VARCHAR(36),
    code        VARCHAR(40),
    name        VARCHAR(120),
    sort_order  INTEGER,
    is_active   BOOLEAN,
    created_at  TIMESTAMPTZ,
    updated_at  TIMESTAMPTZ,
    deleted_at  TIMESTAMPTZ
);
ALTER TABLE gift ADD COLUMN animation_code VARCHAR(40);
