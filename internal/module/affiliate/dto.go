package affiliate

import "time"

// SignUpInput is POST /affiliate/sign-up (public). Username is the sign-in name; Code is what buyers
// type. Shape only here: formats, password rules and uniqueness are checked by the service.
type SignUpInput struct {
	Name              string `json:"name" validate:"required,max=100"`
	Email             string `json:"email" validate:"required,max=255"`
	Phone             string `json:"phone" validate:"required,max=30"`
	Username          string `json:"username" validate:"required,max=30"`
	Password          string `json:"password" validate:"required"`
	PasswordConfirm   string `json:"password_confirm" validate:"required"`
	Code              string `json:"code" validate:"required,max=30"`
	PromoChannel      string `json:"promo_channel" validate:"max=500"`
	BankName          string `json:"bank_name" validate:"required,max=100"`
	BankAccountNumber string `json:"bank_account_number" validate:"required,max=40"`
	BankAccountHolder string `json:"bank_account_holder" validate:"required,max=150"`
}

// SignUpOutput is the answer to a sign-up: always pending until an admin approves it.
type SignUpOutput struct {
	Status Status `json:"status"`
}

// SignInInput is POST /affiliate/sign-in.
type SignInInput struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
}

// SetPasswordInput is POST /admin/affiliates/:id/password.
type SetPasswordInput struct {
	Password string `json:"password" validate:"required"`
}

// UpdateBankInput is PUT /affiliate/me/bank.
type UpdateBankInput struct {
	BankName          string `json:"bank_name" validate:"required,max=100"`
	BankAccountNumber string `json:"bank_account_number" validate:"required,max=40"`
	BankAccountHolder string `json:"bank_account_holder" validate:"required,max=150"`
}

// MeOutput is the affiliate's own view. The bank number is always masked; email and phone are not
// part of it (admin-only).
type MeOutput struct {
	ID                string     `json:"id"`
	Username          string     `json:"username"`
	Name              string     `json:"name"`
	Status            Status     `json:"status"`
	Code              string     `json:"code"` // the voucher code once active, else the requested one
	Link              string     `json:"link,omitempty"`
	PromoChannel      string     `json:"promo_channel"`
	BankName          string     `json:"bank_name"`
	BankAccountMasked string     `json:"bank_account_masked"`
	BankAccountHolder string     `json:"bank_account_holder"`
	BankUpdatedAt     *time.Time `json:"bank_updated_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	// The fields below are filled by Me only.
	DiscountAmount    int64          `json:"discount_amount,omitempty"`
	CommissionPercent *int           `json:"commission_percent,omitempty"`
	Totals            *Totals        `json:"totals,omitempty"`
	Commissions       []MeCommission `json:"commissions"`
	Payouts           []MePayout     `json:"payouts"`
}

// MeCommission is one commission as the affiliate sees it: no buyer, order or song.
type MeCommission struct {
	Date       time.Time        `json:"date"`
	AmountPaid int64            `json:"amount_paid"`
	Commission int64            `json:"commission"`
	Status     CommissionStatus `json:"status"`
}

// MePayout is one transfer the affiliate received.
type MePayout struct {
	Date      time.Time `json:"date"`
	Amount    int64     `json:"amount"`
	Reference string    `json:"reference"`
}

// PayoutInput is POST /admin/affiliates/:id/payouts. No CommissionIDs means every unpaid commission.
type PayoutInput struct {
	CommissionIDs []string  `json:"commission_ids"`
	TransferredAt time.Time `json:"transferred_at"`
	Reference     string    `json:"reference" validate:"max=200"`
}

// PayoutOutput is the recorded transfer. The bank number is masked.
type PayoutOutput struct {
	ID                string    `json:"id"`
	AffiliateID       string    `json:"affiliate_id"`
	Amount            int64     `json:"amount"`
	CommissionCount   int       `json:"commission_count"`
	TransferredAt     time.Time `json:"transferred_at"`
	Reference         string    `json:"reference"`
	BankName          string    `json:"bank_name"`
	BankAccountMasked string    `json:"bank_account_masked"`
	BankAccountHolder string    `json:"bank_account_holder"`
	CreatedAt         time.Time `json:"created_at"`
}

// VoidInput is POST /admin/affiliate-commissions/:id/void.
type VoidInput struct {
	Reason string `json:"reason" validate:"required,max=500"`
}

// ApproveInput is POST /admin/affiliates/:id/approve. Everything is optional: the code defaults to
// the requested one, the percent and the discount to the program defaults.
type ApproveInput struct {
	Code              string `json:"code" validate:"max=30"`
	CommissionPercent *int   `json:"commission_percent"`
	DiscountAmount    *int64 `json:"discount_amount"`
}

// SettingsInput is PUT /admin/affiliate-settings. A nil Enabled keeps the current value, so a body that
// omits it cannot close registration by accident.
type SettingsInput struct {
	DefaultCommissionPercent int   `json:"default_commission_percent"`
	DefaultDiscountAmount    int64 `json:"default_discount_amount"`
	Enabled                  *bool `json:"enabled"`
}

// AdminUpdateInput is PATCH /admin/affiliates/:id; only set fields change. DiscountAmount updates the
// affiliate's voucher.
type AdminUpdateInput struct {
	CommissionPercent *int    `json:"commission_percent"`
	DiscountAmount    *int64  `json:"discount_amount"`
	Note              *string `json:"note"`
}

// AdminAffiliateOutput is one affiliate in the admin list. The bank number is masked. Username, Name,
// Email and Phone are the affiliate's own account details (on rows from the old customer-login flow
// they fall back to the linked user's); UserID/UserName/UserEmail describe that linked customer
// account and are empty for new sign-ups.
type AdminAffiliateOutput struct {
	ID                string     `json:"id"`
	Username          string     `json:"username"`
	Name              string     `json:"name"`
	Email             string     `json:"email"`
	Phone             string     `json:"phone"`
	UserID            string     `json:"user_id"`
	UserName          string     `json:"user_name"`
	UserEmail         string     `json:"user_email"`
	Status            Status     `json:"status"`
	Code              string     `json:"code"`
	CommissionPercent *int       `json:"commission_percent"` // nil: the default applies
	EffectivePercent  int        `json:"effective_percent"`
	DiscountAmount    int64      `json:"discount_amount"` // the voucher's; 0 before approval
	PromoChannel      string     `json:"promo_channel"`
	BankName          string     `json:"bank_name"`
	BankAccountMasked string     `json:"bank_account_masked"`
	BankAccountHolder string     `json:"bank_account_holder"`
	BankUpdatedAt     *time.Time `json:"bank_updated_at,omitempty"`
	Note              string     `json:"note"`
	VoucherID         string     `json:"voucher_id,omitempty"`
	ApprovedAt        *time.Time `json:"approved_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	// Totals is filled by AdminList and AdminGet only.
	Totals *Totals `json:"totals,omitempty"`
}

// AdminAffiliateDetail is GET /admin/affiliates/:id. BankUpdatedAt and LastPayoutAt let the UI flag
// "Rekening diubah" when the bank changed after the last payout.
type AdminAffiliateDetail struct {
	AdminAffiliateOutput
	UserPhone    string            `json:"user_phone"` // the linked customer account's; see Phone
	LastPayoutAt *time.Time        `json:"last_payout_at,omitempty"`
	Commissions  []AdminCommission `json:"commissions"`
	Payouts      []AdminPayout     `json:"payouts"`
}

// AdminCommission is one commission as the admin sees it, newest first.
type AdminCommission struct {
	ID            string           `json:"id"`
	Date          time.Time        `json:"date"`
	AmountPaid    int64            `json:"amount_paid"`
	Commission    int64            `json:"commission"`
	Percent       int              `json:"percent"`
	Status        CommissionStatus `json:"status"`
	VoidReason    string           `json:"void_reason,omitempty"`
	PayoutID      string           `json:"payout_id,omitempty"`
	OrderID       string           `json:"order_id"`
	InvoiceNumber string           `json:"invoice_number,omitempty"`
}

// AdminPayout is one recorded transfer, newest first. The bank number is masked.
type AdminPayout struct {
	ID                string    `json:"id"`
	Amount            int64     `json:"amount"`
	TransferredAt     time.Time `json:"transferred_at"`
	Reference         string    `json:"reference"`
	BankName          string    `json:"bank_name"`
	BankAccountMasked string    `json:"bank_account_masked"`
	BankAccountHolder string    `json:"bank_account_holder"`
}

// ProgramOutput is GET /affiliate/program (public).
type ProgramOutput struct {
	Enabled                  bool  `json:"enabled"`
	DefaultDiscountAmount    int64 `json:"default_discount_amount"`
	DefaultCommissionPercent int   `json:"default_commission_percent"`
}

// RevealOutput is POST /admin/affiliates/:id/reveal-account.
type RevealOutput struct {
	BankAccountNumber string `json:"bank_account_number"`
}

// NoteInput is the body of reject and suspend.
type NoteInput struct {
	Note string `json:"note" validate:"max=500"`
}
