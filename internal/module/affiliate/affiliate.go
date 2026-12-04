// Package affiliate runs the affiliate program: people sign up with their own username and password,
// an admin approves them, they sign in to their dashboard (own session, not the customer login), and
// each approved affiliate gets a voucher (type affiliate, owned by the pricing module) whose buyers earn
// the affiliate a percentage. Tables: affiliate, affiliate_commission, affiliate_payout; the program
// settings live in the setting table (key affiliate_program).
package affiliate

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/yourorg/music-api/internal/module/audit"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

// SettingKey is the setting row that holds Settings as JSON.
const SettingKey = "affiliate_program"

// Defaults used until an admin saves the settings.
const (
	DefaultCommissionPercent = 20
	DefaultDiscountPercent   = 10
)

var (
	// ErrNotFound is returned when no live row matches.
	ErrNotFound = errors.New("affiliate: not found")
	// ErrCodeTaken is returned by the repository when the code is already used by a live voucher or
	// by another non-rejected affiliate's requested code.
	ErrCodeTaken = errors.New("affiliate: code taken")
	// ErrUsernameTaken is returned by the repository when another non-rejected affiliate already uses
	// the username.
	ErrUsernameTaken = errors.New("affiliate: username taken")
	// ErrStatusChanged is returned when a guarded write finds the affiliate no longer in the status the
	// caller read (someone else approved, rejected or suspended it meanwhile).
	ErrStatusChanged = errors.New("affiliate: status changed")
)

// codePattern: affiliate codes after pricing.NormalizeCode.
var codePattern = regexp.MustCompile(`^[A-Z0-9_-]{3,30}$`)

// usernamePattern: sign-in usernames after NormalizeUsername.
var usernamePattern = regexp.MustCompile(`^[a-z0-9._]{3,30}$`)

// NormalizeUsername trims and lowercases a username, so "Rina " and "rina" are one account.
func NormalizeUsername(u string) string { return strings.ToLower(strings.TrimSpace(u)) }

// Status is the affiliate state (affiliate.status).
type Status string

// Affiliate statuses.
const (
	StatusPending   Status = "pending"
	StatusActive    Status = "active"
	StatusRejected  Status = "rejected"
	StatusSuspended Status = "suspended"
)

// Valid reports whether s is a stored status.
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusActive, StatusRejected, StatusSuspended:
		return true
	}
	return false
}

// Affiliate is one program member (table affiliate). It is its own account: Username and
// PasswordHash sign it in, Name/Email/Phone are its contact details. UserID is set only on rows
// created by the old customer-login flow; new sign-ups leave it empty.
type Affiliate struct {
	ID                string
	UserID            string
	Username          string
	PasswordHash      string // bcrypt; never logged, audited or returned
	PasswordChangedAt *time.Time
	Name              string
	Email             string
	Phone             string
	RequestedCode     string
	Status            Status
	CommissionPercent *int // nil: use Settings.DefaultCommissionPercent
	PromoChannel      string
	BankName          string
	BankAccountNumber string
	BankAccountHolder string
	Note              string // admin-only
	VoucherID         string
	BankUpdatedAt     *time.Time
	ApprovedAt        *time.Time
	ApprovedBy        string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Settings are the program settings (setting key affiliate_program).
type Settings struct {
	DefaultCommissionPercent int  `json:"default_commission_percent"`
	DefaultDiscountPercent   int  `json:"default_discount_percent"`
	Enabled                  bool `json:"enabled"` // registration open
}

// DefaultSettings are used while no setting row exists.
func DefaultSettings() Settings {
	return Settings{DefaultCommissionPercent: DefaultCommissionPercent, DefaultDiscountPercent: DefaultDiscountPercent, Enabled: true}
}

// Percent is the commission percent that applies to a under s.
func (a Affiliate) Percent(s Settings) int {
	if a.CommissionPercent != nil {
		return *a.CommissionPercent
	}
	return s.DefaultCommissionPercent
}

// MaskAccount hides a bank account number except its last 4 digits: "•••• 7890".
func MaskAccount(n string) string {
	n = strings.TrimSpace(n)
	if n == "" {
		return "" // not filled in yet
	}
	if len(n) <= 4 {
		return "••••"
	}
	return "•••• " + n[len(n)-4:]
}

// AdminFields are the columns an admin edit may change; nil means "leave as is".
type AdminFields struct {
	CommissionPercent *int
	Note              *string
}

// Repository is the storage the service needs (GormRepository).
type Repository interface {
	GetByID(ctx context.Context, id string) (Affiliate, error)
	// ListByUsername returns every live row with username (a rejected applicant's row may sit next to
	// a newer one), newest first.
	ListByUsername(ctx context.Context, username string) ([]Affiliate, error)
	// List returns live affiliates, newest first; empty status means all.
	List(ctx context.Context, status Status) ([]Affiliate, error)
	// Create inserts a. It re-checks, under a lock, that no other non-rejected affiliate has the
	// username (ErrUsernameTaken) and that the code is free among live vouchers and non-rejected
	// affiliates (ErrCodeTaken).
	Create(ctx context.Context, a Affiliate) error
	// Reopen resets a rejected affiliate to pending with the new sign-up data, only if it is still
	// rejected (ErrStatusChanged), re-checking username and code under the lock. The password is kept.
	Reopen(ctx context.Context, a Affiliate) error
	// SetPassword writes only password_hash, password_changed_at and updated_at.
	SetPassword(ctx context.Context, id, hash string, at time.Time) error
	// UpdateBank writes only the bank columns, bank_updated_at and updated_at.
	UpdateBank(ctx context.Context, a Affiliate) error
	// UpdateAdmin writes only the columns set in f (plus updated_at); unset ones are left alone, so a
	// stale snapshot cannot overwrite a concurrent change.
	UpdateAdmin(ctx context.Context, id string, f AdminFields, at time.Time) error
	// Reject sets status rejected and the note, only if the row is still pending (ErrStatusChanged).
	Reject(ctx context.Context, a Affiliate) error
	// Approve, in one transaction: moves pending -> active (ErrStatusChanged otherwise), re-checks
	// v.Code is free (ErrCodeTaken) and inserts v via pricing CreateVoucherTx.
	Approve(ctx context.Context, a Affiliate, v pricing.Voucher) error
	// Suspend, in one transaction: moves active -> suspended (ErrStatusChanged otherwise) and
	// switches the voucher voucherID off.
	Suspend(ctx context.Context, a Affiliate, voucherID string) error
	GetSettings(ctx context.Context) (Settings, error) // ErrNotFound when never saved
	SaveSettings(ctx context.Context, s Settings, at time.Time) error

	// CreateCommissionOnce inserts c unless a live commission already exists for c.PaymentOrderID.
	// In one transaction it locks the affiliate row (SELECT ... FOR UPDATE), so two concurrent
	// notifications for one order cannot both insert. created is false when it skipped.
	CreateCommissionOnce(ctx context.Context, c Commission) (created bool, err error)
	GetCommission(ctx context.Context, id string) (Commission, error) // ErrNotFound
	// ListCommissions returns the affiliate's commissions, newest first; limit 0 means all.
	ListCommissions(ctx context.Context, affiliateID string, limit int) ([]Commission, error)
	CommissionTotals(ctx context.Context, affiliateID string) (Totals, error)
	// VoidCommission voids the commission only if it is still unpaid (ErrCommissionChanged otherwise).
	VoidCommission(ctx context.Context, id, reason string, at time.Time) (err error)
	// CreatePayout, in one transaction, locks the affiliate row, picks the affiliate's unpaid
	// commissions (all, or exactly ids: ErrCommissionChanged if any is missing, foreign or not
	// unpaid), inserts p with the summed amount and marks them paid with p.ID, only while they are
	// still unpaid. ErrNothingToPay when no unpaid commission matched. The result carries Amount and Count.
	CreatePayout(ctx context.Context, p Payout, ids []string) (Payout, error)
	// ListPayouts returns the affiliate's payouts, newest transfer first.
	ListPayouts(ctx context.Context, affiliateID string) ([]Payout, error)
}

// VoucherStore is the part of pricing.Store the service uses.
type VoucherStore interface {
	VoucherByCode(ctx context.Context, code string) (pricing.Voucher, error)
	GetVoucher(ctx context.Context, id string) (pricing.Voucher, error)
	// SetVoucherDiscountPercent changes only the percent discount (and updated_at), never is_active, quota or expiry.
	SetVoucherDiscountPercent(ctx context.Context, id string, percent int, at time.Time) error
}

// Users looks up the customer account linked to an affiliate row from the old flow (UserID set).
type Users interface {
	GetByID(ctx context.Context, id string) (user.User, error)
}

// Auditor records changes (audit.GormRecorder).
type Auditor interface {
	Record(ctx context.Context, e audit.Entry) error
}
