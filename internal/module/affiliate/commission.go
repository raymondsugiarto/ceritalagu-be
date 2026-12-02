package affiliate

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

// CommissionStatus is the commission state (affiliate_commission.status).
type CommissionStatus string

// Commission statuses.
const (
	CommissionUnpaid CommissionStatus = "unpaid"
	CommissionPaid   CommissionStatus = "paid"
	CommissionVoid   CommissionStatus = "void"
)

// maxReferenceLen is the payout reference column size.
const maxReferenceLen = 200

// meCommissionLimit is how many recent commissions the affiliate dashboard shows.
const meCommissionLimit = 50

var (
	// ErrNothingToPay is returned by CreatePayout when no unpaid commission matched.
	ErrNothingToPay = errors.New("affiliate: nothing to pay")
	// ErrCommissionChanged is returned when a guarded commission write finds a row that is no longer
	// unpaid, does not belong to the affiliate, or no longer exists.
	ErrCommissionChanged = errors.New("affiliate: commission changed")
)

// Commission is one earned commission (table affiliate_commission), one per paid order.
type Commission struct {
	ID                string
	AffiliateID       string
	PaymentOrderID    string
	VoucherID         string
	OrderAmount       int64 // what the buyer paid
	CommissionPercent int   // snapshot at the time the order was paid
	CommissionAmount  int64 // floor(OrderAmount * percent / 100)
	Status            CommissionStatus
	PayoutID          string
	VoidReason        string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Payout is one manual bank transfer (table affiliate_payout). Count is not stored: it is how many
// commissions the payout settled, filled in by CreatePayout.
type Payout struct {
	ID                string
	AffiliateID       string
	Amount            int64
	TransferredAt     time.Time
	Reference         string
	BankName          string
	BankAccountMasked string
	BankAccountHolder string
	CreatedBy         string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Count             int
}

// Totals summarise an affiliate's commissions. SalesCount is the number of non-void commissions (one
// per paid order); SalesAmount is what buyers paid on them, and Unpaid/Paid are commission money,
// all whole IDR.
type Totals struct {
	SalesCount  int64 `json:"sales"`
	SalesAmount int64 `json:"sales_amount"`
	Unpaid      int64 `json:"unpaid"`
	Paid        int64 `json:"paid"`
}

// EarnInput is one paid order that used a voucher.
type EarnInput struct {
	OrderID   string
	VoucherID string
	Amount    int64 // what the buyer paid
	PaidAt    time.Time
}

// Earn records the commission for a paid order. It does nothing when the voucher is not an affiliate
// voucher, and it is idempotent per order, so every SUCCESS notification may call it. A suspended
// affiliate still earns: the buyer used a code that was valid when the order was opened.
func (s *Service) Earn(ctx context.Context, in EarnInput) error {
	if in.OrderID == "" || in.VoucherID == "" || in.Amount <= 0 {
		return nil
	}
	v, err := s.vouchers.GetVoucher(ctx, in.VoucherID)
	if errors.Is(err, pricing.ErrNotFound) {
		s.log.WarnContext(ctx, "affiliate earn: voucher not found", "order_id", in.OrderID, "voucher_id", in.VoucherID)
		return nil
	}
	if err != nil {
		return apperror.Internal(err)
	}
	if v.Type != pricing.VoucherAffiliate {
		return nil
	}
	a, err := s.repo.GetByID(ctx, v.AffiliateID)
	if errors.Is(err, ErrNotFound) {
		s.log.WarnContext(ctx, "affiliate earn: affiliate not found", "order_id", in.OrderID, "affiliate_id", v.AffiliateID)
		return nil
	}
	if err != nil {
		return apperror.Internal(err)
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	percent := a.Percent(st)
	amount := in.Amount * int64(percent) / 100
	if amount <= 0 {
		return nil // a 0% affiliate earns nothing worth a row
	}
	at := in.PaidAt
	if at.IsZero() {
		at = s.now()
	}
	c := Commission{ID: uuid.NewString(), AffiliateID: a.ID, PaymentOrderID: in.OrderID, VoucherID: v.ID,
		OrderAmount: in.Amount, CommissionPercent: percent, CommissionAmount: amount, Status: CommissionUnpaid,
		CreatedAt: at, UpdatedAt: at}
	created, err := s.repo.CreateCommissionOnce(ctx, c)
	if err != nil {
		return apperror.Internal(err)
	}
	if created {
		s.log.InfoContext(ctx, "affiliate commission earned", "affiliate_id", a.ID, "order_id", in.OrderID, "amount", amount, "percent", percent)
	}
	return nil
}

// Me returns the signed-in affiliate's dashboard (a comes from the session). Commission rows carry no
// buyer identity: only date, amount paid, commission and status.
func (s *Service) Me(ctx context.Context, a Affiliate) (MeOutput, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return MeOutput{}, err
	}
	code, discount := a.RequestedCode, int64(0)
	if a.VoucherID != "" {
		if v, err := s.vouchers.GetVoucher(ctx, a.VoucherID); err == nil {
			code, discount = v.Code, v.DiscountAmount
		}
	}
	out := s.toMe(a, code)
	percent := a.Percent(st)
	out.DiscountAmount, out.CommissionPercent = discount, &percent
	totals, err := s.repo.CommissionTotals(ctx, a.ID)
	if err != nil {
		return MeOutput{}, apperror.Internal(err)
	}
	out.Totals = &totals
	cs, err := s.repo.ListCommissions(ctx, a.ID, meCommissionLimit)
	if err != nil {
		return MeOutput{}, apperror.Internal(err)
	}
	for _, c := range cs {
		out.Commissions = append(out.Commissions, MeCommission{Date: c.CreatedAt, AmountPaid: c.OrderAmount,
			Commission: c.CommissionAmount, Status: c.Status})
	}
	ps, err := s.repo.ListPayouts(ctx, a.ID)
	if err != nil {
		return MeOutput{}, apperror.Internal(err)
	}
	for _, p := range ps {
		out.Payouts = append(out.Payouts, MePayout{Date: p.TransferredAt, Amount: p.Amount, Reference: p.Reference})
	}
	return out, nil
}

// Payout records a manual transfer to the affiliate and marks the commissions it covers paid, in one
// transaction. With no CommissionIDs it covers every unpaid commission; given IDs must all belong to
// the affiliate and still be unpaid (409 otherwise). Nothing unpaid is a 400.
func (s *Service) Payout(ctx context.Context, actorID, affiliateID string, in PayoutInput) (PayoutOutput, error) {
	ref := strings.TrimSpace(in.Reference)
	if len(ref) > maxReferenceLen {
		return PayoutOutput{}, apperror.BadRequest("Referensi maksimal 200 karakter.")
	}
	a, err := s.get(ctx, affiliateID)
	if err != nil {
		return PayoutOutput{}, err
	}
	if strings.TrimSpace(a.BankAccountNumber) == "" {
		return PayoutOutput{}, apperror.Conflict("Afiliasi belum mengisi rekening. Minta afiliasi mengisi rekening di dashboard dulu.")
	}
	now := s.now()
	at := in.TransferredAt
	if at.IsZero() {
		at = now
	}
	p := Payout{ID: uuid.NewString(), AffiliateID: a.ID, TransferredAt: at, Reference: ref, BankName: a.BankName,
		BankAccountMasked: MaskAccount(a.BankAccountNumber), BankAccountHolder: a.BankAccountHolder,
		CreatedBy: actorID, CreatedAt: now, UpdatedAt: now}
	p, err = s.repo.CreatePayout(ctx, p, uniqueIDs(in.CommissionIDs))
	switch {
	case errors.Is(err, ErrNothingToPay):
		return PayoutOutput{}, apperror.BadRequest("Tidak ada komisi yang belum dibayar.")
	case errors.Is(err, ErrCommissionChanged):
		return PayoutOutput{}, apperror.Conflict("Ada komisi yang sudah dibayar, dibatalkan, atau bukan milik afiliasi ini. Muat ulang halaman.")
	case err != nil:
		return PayoutOutput{}, mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.payout", "affiliate", a.ID, map[string]any{
		"payout_id": p.ID, "amount": p.Amount, "commissions": p.Count, "reference": p.Reference,
		"transferred_at": p.TransferredAt, "bank_name": p.BankName, "bank_account": p.BankAccountMasked,
		"bank_account_holder": p.BankAccountHolder})
	return PayoutOutput{ID: p.ID, AffiliateID: p.AffiliateID, Amount: p.Amount, CommissionCount: p.Count,
		TransferredAt: p.TransferredAt, Reference: p.Reference, BankName: p.BankName,
		BankAccountMasked: p.BankAccountMasked, BankAccountHolder: p.BankAccountHolder, CreatedAt: p.CreatedAt}, nil
}

// VoidCommission cancels an unpaid commission (fraud, manual refund). Paid or already void ones are
// a 409.
func (s *Service) VoidCommission(ctx context.Context, actorID, id, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return apperror.BadRequest("Alasan wajib diisi.")
	}
	c, err := s.repo.GetCommission(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return apperror.NotFound("Komisi tidak ditemukan.")
	}
	if err != nil {
		return apperror.Internal(err)
	}
	if c.Status != CommissionUnpaid {
		return commissionConflict()
	}
	if err := s.repo.VoidCommission(ctx, id, reason, s.now()); err != nil {
		if errors.Is(err, ErrCommissionChanged) {
			return commissionConflict()
		}
		return mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.commission_void", "affiliate_commission", id, map[string]any{
		"affiliate_id": c.AffiliateID, "payment_order_id": c.PaymentOrderID, "amount": c.CommissionAmount, "reason": reason})
	return nil
}

// OwnerOf returns the affiliate's own contact details for the buyer self-use check: the row's email
// and phone, plus the user ID (and any missing detail) of the customer account when the row is linked
// to one (old flow). 404 when the affiliate does not exist.
func (s *Service) OwnerOf(ctx context.Context, affiliateID string) (user.User, error) {
	a, err := s.get(ctx, affiliateID)
	if err != nil {
		return user.User{}, err
	}
	u, _, err := s.contactOf(ctx, a)
	if err != nil {
		return user.User{}, apperror.Internal(err)
	}
	return u, nil
}

func commissionConflict() error {
	return apperror.Conflict("Komisi ini sudah dibayar atau dibatalkan, muat ulang halaman.")
}

func uniqueIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
