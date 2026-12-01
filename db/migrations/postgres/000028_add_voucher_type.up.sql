-- type: who owns the voucher, 'manual' (admin) or 'affiliate'. affiliate_id: the affiliate that owns an
-- affiliate voucher, NULL for manual ones. Both are plain columns: the app enforces the values.
ALTER TABLE voucher
    ADD COLUMN IF NOT EXISTS type VARCHAR(20),
    ADD COLUMN IF NOT EXISTS affiliate_id VARCHAR(36);

-- One-off data fix (the only DML in the migrations): every voucher that exists before this migration
-- was created by an admin, so mark it manual. No default is set, so new rows always carry a type.
UPDATE voucher SET type = 'manual' WHERE type IS NULL;
