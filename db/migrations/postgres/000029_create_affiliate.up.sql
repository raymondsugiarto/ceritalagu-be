-- affiliate: one per user. status: pending | active | rejected | suspended. commission_percent: 0-100,
-- NULL means "use the default from the affiliate_program setting". voucher_id: the affiliate voucher
-- created on approval. bank_updated_at: when the bank details last changed (admin double-checks it
-- before a transfer). note is admin-only. All values are enforced by the app.
CREATE TABLE IF NOT EXISTS affiliate (
    id                    VARCHAR(36) PRIMARY KEY,
    user_id               VARCHAR(36),
    status                VARCHAR(20),
    requested_code        VARCHAR(30),
    commission_percent    INTEGER,
    promo_channel         VARCHAR(500),
    bank_name             VARCHAR(100),
    bank_account_number   VARCHAR(40),
    bank_account_holder   VARCHAR(150),
    note                  TEXT,
    voucher_id            VARCHAR(36),
    bank_updated_at       TIMESTAMPTZ,
    approved_at           TIMESTAMPTZ,
    approved_by           VARCHAR(36),
    created_at            TIMESTAMPTZ,
    updated_at            TIMESTAMPTZ,
    deleted_at            TIMESTAMPTZ
);

-- affiliate_commission: one per paid order that used an affiliate voucher. commission_percent is a
-- snapshot; commission_amount is floor(order_amount * percent / 100) in whole IDR.
-- status: unpaid | paid | void.
CREATE TABLE IF NOT EXISTS affiliate_commission (
    id                    VARCHAR(36) PRIMARY KEY,
    affiliate_id          VARCHAR(36),
    payment_order_id      VARCHAR(36),
    voucher_id            VARCHAR(36),
    order_amount          BIGINT,
    commission_percent    INTEGER,
    commission_amount     BIGINT,
    status                VARCHAR(20),
    payout_id             VARCHAR(36),
    void_reason           TEXT,
    created_at            TIMESTAMPTZ,
    updated_at            TIMESTAMPTZ,
    deleted_at            TIMESTAMPTZ
);

-- affiliate_payout: one manual bank transfer. The bank_* columns are a snapshot at transfer time
-- (the number is stored masked).
CREATE TABLE IF NOT EXISTS affiliate_payout (
    id                    VARCHAR(36) PRIMARY KEY,
    affiliate_id          VARCHAR(36),
    amount                BIGINT,
    transferred_at        TIMESTAMPTZ,
    reference             VARCHAR(200),
    bank_name             VARCHAR(100),
    bank_account_masked   VARCHAR(40),
    bank_account_holder   VARCHAR(150),
    created_by            VARCHAR(36),
    created_at            TIMESTAMPTZ,
    updated_at            TIMESTAMPTZ,
    deleted_at            TIMESTAMPTZ
);
