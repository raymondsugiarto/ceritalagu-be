// Package pricing holds what a full song costs: the normal price (shown struck through), the sale
// price the customer actually pays, the minimum a checkout may charge, and discount vouchers.
// Prices live in the setting table (key song_pricing); vouchers in the voucher table.
package pricing

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/yourorg/music-api/internal/module/audit"
)

// SettingKey is the setting row that holds Prices as JSON.
const SettingKey = "song_pricing"

// DefaultMinPayable is the lowest total a checkout may charge when no setting row exists (DOKU cannot charge Rp0).
const DefaultMinPayable int64 = 10000

// ErrNotFound is returned when no live row matches.
var ErrNotFound = errors.New("pricing: not found")

// codePattern: voucher codes after trimming and uppercasing.
var codePattern = regexp.MustCompile(`^[A-Z0-9_-]{3,30}$`)

// Prices are whole IDR.
type Prices struct {
	Normal     int64 `json:"normal_price"`
	Sale       int64 `json:"sale_price"`
	MinPayable int64 `json:"min_payable"`
}

// VoucherType says who owns a voucher: an admin (manual) or an affiliate.
type VoucherType string

// Voucher types stored in voucher.type.
const (
	VoucherManual    VoucherType = "manual"
	VoucherAffiliate VoucherType = "affiliate"
)

// Voucher is one discount code (table voucher).
type Voucher struct {
	ID              string
	Code            string
	DiscountAmount  int64     // whole IDR off the sale price (manual vouchers)
	DiscountPercent int       // 0: use DiscountAmount; 1-100: that share of the sale price (affiliate vouchers)
	Quota           int       // affiliate vouchers: 0 means unlimited
	ExpiresAt       time.Time // affiliate vouchers: zero means never expires
	Type            VoucherType
	AffiliateID     string // set for affiliate vouchers
	IsActive        bool
	IsPublic        bool  // promoted on the public site (the landing banner)
	Used            int64 // live orders using it (filled by List only)
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Unlimited reports whether v has no use limit (an affiliate voucher with quota 0).
func (v Voucher) Unlimited() bool { return v.Type == VoucherAffiliate && v.Quota == 0 }

// Expired reports whether v can no longer be used at now. Only an affiliate voucher may have a zero
// ExpiresAt, which means it never expires; for any other voucher zero is a past date.
func (v Voucher) Expired(now time.Time) bool {
	if v.Type == VoucherAffiliate && v.ExpiresAt.IsZero() {
		return false
	}
	return !now.Before(v.ExpiresAt)
}

// Promo is the voucher promoted to the public site, with the discount it really gives: the quote
// clamps a large voucher so the total never drops below the minimum payable.
type Promo struct {
	Code           string
	DiscountAmount int64
	Total          int64
	NormalPrice    int64
	SalePrice      int64
	ExpiresAt      time.Time
}

// Quote applies v (may be nil) to p: the discount actually given and the total to charge. A voucher
// that covers the whole price makes the total 0 (free). Any other total never drops below p.MinPayable,
// because DOKU cannot charge a small amount, so a partial discount is cut down rather than made free.
func Quote(p Prices, v *Voucher) (discount, total int64) {
	total = p.Sale
	if v != nil {
		off := v.DiscountAmount
		if v.DiscountPercent > 0 {
			off = p.Sale * int64(v.DiscountPercent) / 100 // rounded down to whole IDR
		}
		if off >= p.Sale {
			total = 0 // the voucher covers the whole price: the order is free and settled without DOKU
		} else {
			total = max(p.Sale-off, min(p.MinPayable, p.Sale))
		}
	}
	return p.Sale - total, total
}

// Store is the storage the service needs (GormRepository).
type Store interface {
	GetPrices(ctx context.Context) (Prices, error) // ErrNotFound when never saved
	SavePrices(ctx context.Context, p Prices, at time.Time) error
	// ListVouchers returns the live vouchers of type typ with their usage at now; empty typ means all.
	ListVouchers(ctx context.Context, now time.Time, typ VoucherType) ([]Voucher, error)
	// ListPublicVouchers returns the promoted live vouchers with their usage at now.
	ListPublicVouchers(ctx context.Context, now time.Time) ([]Voucher, error)
	GetVoucher(ctx context.Context, id string) (Voucher, error)
	VoucherByCode(ctx context.Context, code string) (Voucher, error)
	CreateVoucher(ctx context.Context, v Voucher) error
	UpdateVoucher(ctx context.Context, v Voucher) error
	ArchiveVoucher(ctx context.Context, id string, at time.Time) error
}

// Auditor records back-office changes (audit.GormRecorder).
type Auditor interface {
	Record(ctx context.Context, e audit.Entry) error
}
