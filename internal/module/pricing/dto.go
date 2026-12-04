package pricing

import "time"

// UpdatePricesInput is PUT /admin/pricing (whole IDR).
type UpdatePricesInput struct {
	NormalPrice int64 `json:"normal_price" validate:"min=0"`
	SalePrice   int64 `json:"sale_price" validate:"min=0"`
	MinPayable  int64 `json:"min_payable" validate:"min=0"`
}

// PricesOutput is the admin price form.
type PricesOutput struct {
	NormalPrice int64  `json:"normal_price"`
	SalePrice   int64  `json:"sale_price"`
	MinPayable  int64  `json:"min_payable"`
	Currency    string `json:"currency"`
}

// CreateVoucherInput is the admin "add voucher" form. Code is fixed after creation.
type CreateVoucherInput struct {
	Code           string    `json:"code" validate:"required,max=30"`
	DiscountAmount int64     `json:"discount_amount"`
	Quota          int       `json:"quota"`
	ExpiresAt      time.Time `json:"expires_at"`
	IsActive       *bool     `json:"is_active"` // default true
	IsPublic       *bool     `json:"is_public"` // default false: shown on the public landing banner
}

// UpdateVoucherInput changes only the fields that are set.
type UpdateVoucherInput struct {
	DiscountAmount *int64     `json:"discount_amount"`
	Quota          *int       `json:"quota"`
	ExpiresAt      *time.Time `json:"expires_at"`
	IsActive       *bool      `json:"is_active"`
	IsPublic       *bool      `json:"is_public"`
}

// VoucherStatus is how the admin list labels a voucher.
type VoucherStatus string

// Voucher statuses (derived, not stored).
const (
	VoucherActive    VoucherStatus = "active"
	VoucherInactive  VoucherStatus = "inactive"
	VoucherExpired   VoucherStatus = "expired"
	VoucherExhausted VoucherStatus = "exhausted"
)

// VoucherOutput is a voucher as the admin sees it.
type VoucherOutput struct {
	ID              string        `json:"id"`
	Code            string        `json:"code"`
	Type            VoucherType   `json:"type"`
	AffiliateID     string        `json:"affiliate_id,omitempty"`
	DiscountAmount  int64         `json:"discount_amount"`
	DiscountPercent int           `json:"discount_percent,omitempty"`
	Quota           int           `json:"quota"`
	Used            int64         `json:"used"`
	Remaining       int64         `json:"remaining"`
	ExpiresAt       time.Time     `json:"expires_at"`
	IsActive        bool          `json:"is_active"`
	IsPublic        bool          `json:"is_public"`
	Status          VoucherStatus `json:"status"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// PublicVoucherOutput is the promoted voucher a customer may use right now, with the discount it
// really gives. The landing banner shows it so the advertised code always works.
type PublicVoucherOutput struct {
	Code           string    `json:"code"`
	DiscountAmount int64     `json:"discount_amount"`
	Total          int64     `json:"total"`
	NormalPrice    int64     `json:"normal_price"`
	SalePrice      int64     `json:"sale_price"`
	Currency       string    `json:"currency"`
	ExpiresAt      time.Time `json:"expires_at"`
}

func toPricesOutput(p Prices) PricesOutput {
	return PricesOutput{NormalPrice: p.Normal, SalePrice: p.Sale, MinPayable: p.MinPayable, Currency: "IDR"}
}

func toVoucherOutput(v Voucher, now time.Time) VoucherOutput {
	st := VoucherActive
	switch {
	case !v.IsActive:
		st = VoucherInactive
	case v.Expired(now):
		st = VoucherExpired
	case !v.Unlimited() && v.Used >= int64(v.Quota):
		st = VoucherExhausted
	}
	remaining := max(int64(v.Quota)-v.Used, 0)
	if v.Unlimited() {
		remaining = -1 // unlimited marker
	}
	return VoucherOutput{ID: v.ID, Code: v.Code, Type: v.Type, AffiliateID: v.AffiliateID,
		DiscountAmount: v.DiscountAmount, DiscountPercent: v.DiscountPercent, Quota: v.Quota, Used: v.Used,
		Remaining: remaining, ExpiresAt: v.ExpiresAt, IsActive: v.IsActive,
		IsPublic: v.IsPublic, Status: st, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
