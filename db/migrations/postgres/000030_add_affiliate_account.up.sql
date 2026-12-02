-- Affiliates become their own accounts (public sign-up, username + password sign-in) instead of
-- using the customer login. username: lowercase ^[a-z0-9._]{3,30}$, unique among non-rejected
-- affiliates (enforced by the app under an advisory lock). password_hash: bcrypt. name, email and
-- phone are the affiliate's contact details. password_changed_at: when the password was last set
-- (sign-up or admin reset). user_id stays: it is only set on rows from the old customer-login flow.
ALTER TABLE affiliate
    ADD COLUMN IF NOT EXISTS username VARCHAR(30),
    ADD COLUMN IF NOT EXISTS password_hash VARCHAR(100),
    ADD COLUMN IF NOT EXISTS name VARCHAR(100),
    ADD COLUMN IF NOT EXISTS email VARCHAR(255),
    ADD COLUMN IF NOT EXISTS phone VARCHAR(30),
    ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ;
