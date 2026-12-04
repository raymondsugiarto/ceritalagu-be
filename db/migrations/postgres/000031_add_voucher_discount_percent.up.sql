-- discount_percent: an affiliate voucher gives a share of the sale price instead of a fixed amount.
-- NULL (every older row, and all manual vouchers) means the fixed discount_amount applies.
ALTER TABLE voucher
    ADD COLUMN IF NOT EXISTS discount_percent INTEGER;
