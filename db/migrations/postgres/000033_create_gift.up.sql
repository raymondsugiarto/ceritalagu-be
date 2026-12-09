-- A gift sends a paid song to someone else through a link. The recipient opens it with a 5-character
-- pass code set by the buyer. token: the link (unguessable). pass_code_hash: bcrypt of the normalized
-- code, never returned. pass_code_version: bumped on every code change, so older recipient cookies stop
-- working. status: active | revoked. failed_attempts / locked_until: wrong-code lockout.
CREATE TABLE IF NOT EXISTS gift (
    id                  VARCHAR(36) PRIMARY KEY,
    user_id             VARCHAR(36),
    song_id             VARCHAR(36),
    payment_order_id    VARCHAR(36),
    token               VARCHAR(64),
    pass_code_hash      VARCHAR(128),
    pass_code_version   INT,
    status              VARCHAR(20),
    failed_attempts     INT,
    locked_until        TIMESTAMPTZ,
    opened_count        INT,
    last_opened_at      TIMESTAMPTZ,
    revoked_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ,
    deleted_at          TIMESTAMPTZ
);
