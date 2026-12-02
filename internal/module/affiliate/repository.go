package affiliate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/yourorg/music-api/internal/module/pricing"
)

// codeLockKey is the pg advisory lock that serialises everything that claims a code or a username
// (sign-up, re-apply, approval). The database has no unique constraints, so this lock plus the
// re-check inside the transaction is what keeps two people from getting the same code or username.
// One lock for both: a sign-up claims both at once, and a single lock cannot deadlock.
const codeLockKey int64 = 7_300_029_001

type affiliateRow struct {
	ID                string         `gorm:"column:id;primaryKey"`
	UserID            string         `gorm:"column:user_id"`
	Username          string         `gorm:"column:username"`
	PasswordHash      string         `gorm:"column:password_hash"`
	PasswordChangedAt *time.Time     `gorm:"column:password_changed_at"`
	Name              string         `gorm:"column:name"`
	Email             string         `gorm:"column:email"`
	Phone             string         `gorm:"column:phone"`
	Status            string         `gorm:"column:status"`
	RequestedCode     string         `gorm:"column:requested_code"`
	CommissionPercent *int           `gorm:"column:commission_percent"`
	PromoChannel      string         `gorm:"column:promo_channel"`
	BankName          string         `gorm:"column:bank_name"`
	BankAccountNumber string         `gorm:"column:bank_account_number"`
	BankAccountHolder string         `gorm:"column:bank_account_holder"`
	Note              string         `gorm:"column:note"`
	VoucherID         string         `gorm:"column:voucher_id"`
	BankUpdatedAt     *time.Time     `gorm:"column:bank_updated_at"`
	ApprovedAt        *time.Time     `gorm:"column:approved_at"`
	ApprovedBy        string         `gorm:"column:approved_by"`
	CreatedAt         time.Time      `gorm:"column:created_at"`
	UpdatedAt         time.Time      `gorm:"column:updated_at"`
	DeletedAt         gorm.DeletedAt `gorm:"column:deleted_at"`
}

func (affiliateRow) TableName() string { return "affiliate" }

func fromAffiliate(a Affiliate) *affiliateRow {
	return &affiliateRow{ID: a.ID, UserID: a.UserID, Username: a.Username, PasswordHash: a.PasswordHash,
		PasswordChangedAt: a.PasswordChangedAt, Name: a.Name, Email: a.Email, Phone: a.Phone, Status: string(a.Status), RequestedCode: a.RequestedCode,
		CommissionPercent: a.CommissionPercent, PromoChannel: a.PromoChannel, BankName: a.BankName,
		BankAccountNumber: a.BankAccountNumber, BankAccountHolder: a.BankAccountHolder, Note: a.Note,
		VoucherID: a.VoucherID, BankUpdatedAt: a.BankUpdatedAt, ApprovedAt: a.ApprovedAt, ApprovedBy: a.ApprovedBy,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

func (m affiliateRow) toAffiliate() Affiliate {
	return Affiliate{ID: m.ID, UserID: m.UserID, Username: m.Username, PasswordHash: m.PasswordHash,
		PasswordChangedAt: m.PasswordChangedAt, Name: m.Name, Email: m.Email, Phone: m.Phone, Status: Status(m.Status), RequestedCode: m.RequestedCode,
		CommissionPercent: m.CommissionPercent, PromoChannel: m.PromoChannel, BankName: m.BankName,
		BankAccountNumber: m.BankAccountNumber, BankAccountHolder: m.BankAccountHolder, Note: m.Note,
		VoucherID: m.VoucherID, BankUpdatedAt: m.BankUpdatedAt, ApprovedAt: m.ApprovedAt, ApprovedBy: m.ApprovedBy,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

type settingRow struct {
	ID          string          `gorm:"column:id;primaryKey"`
	SettingKey  string          `gorm:"column:setting_key"`
	Value       json.RawMessage `gorm:"column:value;type:jsonb"`
	Description string          `gorm:"column:description"`
	CreatedAt   time.Time       `gorm:"column:created_at"`
	UpdatedAt   time.Time       `gorm:"column:updated_at"`
	DeletedAt   gorm.DeletedAt  `gorm:"column:deleted_at"`
}

func (settingRow) TableName() string { return "setting" }

// GormRepository stores affiliates in PostgreSQL. Vouchers are written through the pricing
// repository so approval and suspension can share one transaction.
type GormRepository struct {
	db       *gorm.DB
	vouchers *pricing.GormRepository
}

// NewGormRepository wraps db; vouchers writes the affiliate vouchers.
func NewGormRepository(db *gorm.DB, vouchers *pricing.GormRepository) *GormRepository {
	return &GormRepository{db: db, vouchers: vouchers}
}

// GetByID returns ErrNotFound when id is unknown or archived.
func (r *GormRepository) GetByID(ctx context.Context, id string) (Affiliate, error) {
	return r.first(ctx, "id = ?", id)
}

// ListByUsername returns the live rows with username, newest first.
func (r *GormRepository) ListByUsername(ctx context.Context, username string) ([]Affiliate, error) {
	var rows []affiliateRow
	if err := r.db.WithContext(ctx).Where("username = ?", username).Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("select affiliates by username: %w", err)
	}
	out := make([]Affiliate, len(rows))
	for i, m := range rows {
		out[i] = m.toAffiliate()
	}
	return out, nil
}

// List returns live affiliates, newest first; empty status means all.
func (r *GormRepository) List(ctx context.Context, status Status) ([]Affiliate, error) {
	var rows []affiliateRow
	q := r.db.WithContext(ctx).Model(&affiliateRow{})
	if status != "" {
		q = q.Where("status = ?", string(status))
	}
	if err := q.Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("select affiliates: %w", err)
	}
	out := make([]Affiliate, len(rows))
	for i, m := range rows {
		out[i] = m.toAffiliate()
	}
	return out, nil
}

// Create inserts a under the code lock after re-checking the username and the code.
func (r *GormRepository) Create(ctx context.Context, a Affiliate) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCodes(tx); err != nil {
			return err
		}
		if err := checkUsernameFree(tx, a.Username, ""); err != nil {
			return err
		}
		if err := checkCodeFree(tx, a.RequestedCode, ""); err != nil {
			return err
		}
		if err := tx.Create(fromAffiliate(a)).Error; err != nil {
			return fmt.Errorf("insert affiliate: %w", err)
		}
		return nil
	})
}

// Reopen resets a rejected affiliate to pending; username and code are re-checked under the lock.
// The username and the password are not written: the applicant proved they own both.
func (r *GormRepository) Reopen(ctx context.Context, a Affiliate) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCodes(tx); err != nil {
			return err
		}
		if err := checkUsernameFree(tx, a.Username, a.ID); err != nil {
			return err
		}
		if err := checkCodeFree(tx, a.RequestedCode, a.ID); err != nil {
			return err
		}
		return guardedUpdate(tx, a.ID, StatusRejected, map[string]any{
			"status": string(a.Status), "name": a.Name, "email": a.Email, "phone": a.Phone, "requested_code": a.RequestedCode, "commission_percent": nil,
			"promo_channel": a.PromoChannel, "bank_name": a.BankName, "bank_account_number": a.BankAccountNumber,
			"bank_account_holder": a.BankAccountHolder, "bank_updated_at": a.BankUpdatedAt, "voucher_id": "",
			"approved_at": nil, "approved_by": "", "updated_at": a.UpdatedAt})
	})
}

// UpdateBank writes only the bank columns.
func (r *GormRepository) UpdateBank(ctx context.Context, a Affiliate) error {
	return plainUpdate(r.db.WithContext(ctx), a.ID, map[string]any{
		"bank_name": a.BankName, "bank_account_number": a.BankAccountNumber,
		"bank_account_holder": a.BankAccountHolder, "bank_updated_at": a.BankUpdatedAt, "updated_at": a.UpdatedAt})
}

// SetPassword writes only the password columns, whatever the status.
func (r *GormRepository) SetPassword(ctx context.Context, id, hash string, at time.Time) error {
	return plainUpdate(r.db.WithContext(ctx), id, map[string]any{
		"password_hash": hash, "password_changed_at": at, "updated_at": at})
}

// UpdateAdmin writes only the fields set in f.
func (r *GormRepository) UpdateAdmin(ctx context.Context, id string, f AdminFields, at time.Time) error {
	cols := map[string]any{"updated_at": at}
	if f.CommissionPercent != nil {
		cols["commission_percent"] = *f.CommissionPercent
	}
	if f.Note != nil {
		cols["note"] = *f.Note
	}
	return plainUpdate(r.db.WithContext(ctx), id, cols)
}

// Reject moves pending -> rejected.
func (r *GormRepository) Reject(ctx context.Context, a Affiliate) error {
	return guardedUpdate(r.db.WithContext(ctx), a.ID, StatusPending,
		map[string]any{"status": string(StatusRejected), "note": a.Note, "updated_at": a.UpdatedAt})
}

// Approve moves pending -> active, then inserts the voucher, in one transaction. The voucher is only
// inserted when the guarded status update succeeded.
func (r *GormRepository) Approve(ctx context.Context, a Affiliate, v pricing.Voucher) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCodes(tx); err != nil {
			return err
		}
		if err := checkCodeFree(tx, v.Code, a.ID); err != nil {
			return err
		}
		if err := guardedUpdate(tx, a.ID, StatusPending, map[string]any{
			"status": string(StatusActive), "requested_code": a.RequestedCode, "commission_percent": a.CommissionPercent,
			"voucher_id": a.VoucherID, "approved_at": a.ApprovedAt, "approved_by": a.ApprovedBy, "updated_at": a.UpdatedAt}); err != nil {
			return err
		}
		return r.vouchers.CreateVoucherTx(tx, v)
	})
}

// Suspend moves active -> suspended and switches its voucher off in one transaction.
func (r *GormRepository) Suspend(ctx context.Context, a Affiliate, voucherID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := guardedUpdate(tx, a.ID, StatusActive,
			map[string]any{"status": string(StatusSuspended), "note": a.Note, "updated_at": a.UpdatedAt}); err != nil {
			return err
		}
		return r.vouchers.SetVoucherActiveTx(tx, voucherID, false, a.UpdatedAt)
	})
}

// GetSettings reads the affiliate_program setting.
func (r *GormRepository) GetSettings(ctx context.Context) (Settings, error) {
	var row settingRow
	err := r.db.WithContext(ctx).Where("setting_key = ?", SettingKey).Order("updated_at DESC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Settings{}, ErrNotFound
	}
	if err != nil {
		return Settings{}, fmt.Errorf("select setting %s: %w", SettingKey, err)
	}
	var s Settings
	if err := json.Unmarshal(row.Value, &s); err != nil {
		return Settings{}, fmt.Errorf("decode setting %s: %w", SettingKey, err)
	}
	return s, nil
}

// SaveSettings updates the affiliate_program setting, creating it the first time.
func (r *GormRepository) SaveSettings(ctx context.Context, s Settings, at time.Time) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	res := r.db.WithContext(ctx).Model(&settingRow{}).Where("setting_key = ?", SettingKey).
		Updates(map[string]any{"value": gorm.Expr("?::jsonb", string(raw)), "updated_at": at})
	if res.Error != nil {
		return fmt.Errorf("update setting %s: %w", SettingKey, res.Error)
	}
	if res.RowsAffected > 0 {
		return nil
	}
	row := settingRow{ID: uuid.NewString(), SettingKey: SettingKey, Value: raw,
		Description: "Program afiliasi: komisi default (%), diskon default (IDR), pendaftaran dibuka",
		CreatedAt:   at, UpdatedAt: at}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("insert setting %s: %w", SettingKey, err)
	}
	return nil
}

func (r *GormRepository) first(ctx context.Context, where string, arg any) (Affiliate, error) {
	var m affiliateRow
	err := r.db.WithContext(ctx).Where(where, arg).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Affiliate{}, ErrNotFound
	}
	if err != nil {
		return Affiliate{}, fmt.Errorf("select affiliate: %w", err)
	}
	return m.toAffiliate(), nil
}

// lockCodes takes the transaction-scoped advisory lock that serialises code claims.
func lockCodes(tx *gorm.DB) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", codeLockKey).Error; err != nil {
		return fmt.Errorf("lock affiliate codes: %w", err)
	}
	return nil
}

// checkCodeFree returns ErrCodeTaken when another non-rejected affiliate already requested code or a
// live voucher uses it. exceptID is the affiliate being written.
func checkCodeFree(tx *gorm.DB, code, exceptID string) error {
	var n int64
	if err := tx.Model(&affiliateRow{}).Where("requested_code = ? AND status <> ? AND id <> ?", code, string(StatusRejected), exceptID).
		Count(&n).Error; err != nil {
		return fmt.Errorf("count affiliates with code: %w", err)
	}
	if n > 0 {
		return ErrCodeTaken
	}
	if err := tx.Table("voucher").Where("code = ? AND deleted_at IS NULL", code).Count(&n).Error; err != nil {
		return fmt.Errorf("count vouchers with code: %w", err)
	}
	if n > 0 {
		return ErrCodeTaken
	}
	return nil
}

// checkUsernameFree returns ErrUsernameTaken when another non-rejected affiliate already uses
// username. exceptID is the affiliate being written.
func checkUsernameFree(tx *gorm.DB, username, exceptID string) error {
	var n int64
	if err := tx.Model(&affiliateRow{}).Where("username = ? AND status <> ? AND id <> ?", username, string(StatusRejected), exceptID).
		Count(&n).Error; err != nil {
		return fmt.Errorf("count affiliates with username: %w", err)
	}
	if n > 0 {
		return ErrUsernameTaken
	}
	return nil
}

// guardedUpdate applies cols only if the row is still in status from (ErrStatusChanged otherwise).
func guardedUpdate(tx *gorm.DB, id string, from Status, cols map[string]any) error {
	res := tx.Model(&affiliateRow{}).Where("id = ? AND status = ?", id, string(from)).Updates(cols)
	if res.Error != nil {
		return fmt.Errorf("update affiliate %s: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrStatusChanged
	}
	return nil
}

// plainUpdate applies cols to the row whatever its status; callers never pass status or voucher columns.
func plainUpdate(tx *gorm.DB, id string, cols map[string]any) error {
	res := tx.Model(&affiliateRow{}).Where("id = ?", id).Updates(cols)
	if res.Error != nil {
		return fmt.Errorf("update affiliate %s: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

type commissionRow struct {
	ID                string         `gorm:"column:id;primaryKey"`
	AffiliateID       string         `gorm:"column:affiliate_id"`
	PaymentOrderID    string         `gorm:"column:payment_order_id"`
	VoucherID         string         `gorm:"column:voucher_id"`
	OrderAmount       int64          `gorm:"column:order_amount"`
	CommissionPercent int            `gorm:"column:commission_percent"`
	CommissionAmount  int64          `gorm:"column:commission_amount"`
	Status            string         `gorm:"column:status"`
	PayoutID          string         `gorm:"column:payout_id"`
	VoidReason        string         `gorm:"column:void_reason"`
	CreatedAt         time.Time      `gorm:"column:created_at"`
	UpdatedAt         time.Time      `gorm:"column:updated_at"`
	DeletedAt         gorm.DeletedAt `gorm:"column:deleted_at"`
}

func (commissionRow) TableName() string { return "affiliate_commission" }

func (m commissionRow) toCommission() Commission {
	return Commission{ID: m.ID, AffiliateID: m.AffiliateID, PaymentOrderID: m.PaymentOrderID, VoucherID: m.VoucherID,
		OrderAmount: m.OrderAmount, CommissionPercent: m.CommissionPercent, CommissionAmount: m.CommissionAmount,
		Status: CommissionStatus(m.Status), PayoutID: m.PayoutID, VoidReason: m.VoidReason,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

type payoutRow struct {
	ID                string         `gorm:"column:id;primaryKey"`
	AffiliateID       string         `gorm:"column:affiliate_id"`
	Amount            int64          `gorm:"column:amount"`
	TransferredAt     time.Time      `gorm:"column:transferred_at"`
	Reference         string         `gorm:"column:reference"`
	BankName          string         `gorm:"column:bank_name"`
	BankAccountMasked string         `gorm:"column:bank_account_masked"`
	BankAccountHolder string         `gorm:"column:bank_account_holder"`
	CreatedBy         string         `gorm:"column:created_by"`
	CreatedAt         time.Time      `gorm:"column:created_at"`
	UpdatedAt         time.Time      `gorm:"column:updated_at"`
	DeletedAt         gorm.DeletedAt `gorm:"column:deleted_at"`
}

func (payoutRow) TableName() string { return "affiliate_payout" }

// lockAffiliate takes a row lock on the affiliate (SELECT ... FOR UPDATE) for the rest of the
// transaction: commission inserts and payouts of one affiliate are serialised on it.
func lockAffiliate(tx *gorm.DB, id string) error {
	var row affiliateRow
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock affiliate %s: %w", id, err)
	}
	return nil
}

// CreateCommissionOnce inserts c unless the order already has a live commission (any status: a void
// commission is not re-earned). The affiliate row lock makes the check-then-insert race free.
func (r *GormRepository) CreateCommissionOnce(ctx context.Context, c Commission) (bool, error) {
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAffiliate(tx, c.AffiliateID); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&commissionRow{}).Where("payment_order_id = ?", c.PaymentOrderID).Count(&n).Error; err != nil {
			return fmt.Errorf("count commissions of order: %w", err)
		}
		if n > 0 {
			return nil
		}
		row := commissionRow{ID: c.ID, AffiliateID: c.AffiliateID, PaymentOrderID: c.PaymentOrderID, VoucherID: c.VoucherID,
			OrderAmount: c.OrderAmount, CommissionPercent: c.CommissionPercent, CommissionAmount: c.CommissionAmount,
			Status: string(c.Status), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("insert commission: %w", err)
		}
		created = true
		return nil
	})
	return created, err
}

// GetCommission returns ErrNotFound when id is unknown or archived.
func (r *GormRepository) GetCommission(ctx context.Context, id string) (Commission, error) {
	var m commissionRow
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Commission{}, ErrNotFound
	}
	if err != nil {
		return Commission{}, fmt.Errorf("select commission: %w", err)
	}
	return m.toCommission(), nil
}

// ListCommissions returns the affiliate's commissions, newest first; limit 0 means all.
func (r *GormRepository) ListCommissions(ctx context.Context, affiliateID string, limit int) ([]Commission, error) {
	var rows []commissionRow
	q := r.db.WithContext(ctx).Where("affiliate_id = ?", affiliateID).Order("created_at DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("select commissions: %w", err)
	}
	out := make([]Commission, len(rows))
	for i, m := range rows {
		out[i] = m.toCommission()
	}
	return out, nil
}

// CommissionTotals sums the affiliate's live commissions; void ones count nowhere.
func (r *GormRepository) CommissionTotals(ctx context.Context, affiliateID string) (Totals, error) {
	var t Totals
	err := r.db.WithContext(ctx).Model(&commissionRow{}).Where("affiliate_id = ? AND status <> ?", affiliateID, string(CommissionVoid)).
		Select("COUNT(*) AS sales_count, COALESCE(SUM(order_amount), 0)::BIGINT AS sales_amount, "+
			"COALESCE(SUM(CASE WHEN status = ? THEN commission_amount ELSE 0 END), 0)::BIGINT AS unpaid, "+
			"COALESCE(SUM(CASE WHEN status = ? THEN commission_amount ELSE 0 END), 0)::BIGINT AS paid",
			string(CommissionUnpaid), string(CommissionPaid)).Scan(&t).Error
	if err != nil {
		return Totals{}, fmt.Errorf("sum commissions: %w", err)
	}
	return t, nil
}

// VoidCommission voids the commission only while it is unpaid.
func (r *GormRepository) VoidCommission(ctx context.Context, id, reason string, at time.Time) error {
	res := r.db.WithContext(ctx).Model(&commissionRow{}).Where("id = ? AND status = ?", id, string(CommissionUnpaid)).
		Updates(map[string]any{"status": string(CommissionVoid), "void_reason": reason, "updated_at": at})
	if res.Error != nil {
		return fmt.Errorf("void commission %s: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrCommissionChanged
	}
	return nil
}

// CreatePayout inserts the payout and marks its commissions paid in one transaction.
func (r *GormRepository) CreatePayout(ctx context.Context, p Payout, ids []string) (Payout, error) {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockAffiliate(tx, p.AffiliateID); err != nil {
			return err
		}
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("affiliate_id = ? AND status = ?", p.AffiliateID, string(CommissionUnpaid))
		if len(ids) > 0 {
			q = q.Where("id IN ?", ids)
		}
		var rows []commissionRow
		if err := q.Find(&rows).Error; err != nil {
			return fmt.Errorf("select unpaid commissions: %w", err)
		}
		if len(ids) > 0 && len(rows) != len(ids) {
			return ErrCommissionChanged
		}
		if len(rows) == 0 {
			return ErrNothingToPay
		}
		picked := make([]string, len(rows))
		var sum int64
		for i, m := range rows {
			picked[i], sum = m.ID, sum+m.CommissionAmount
		}
		p.Amount, p.Count = sum, len(rows)
		pr := payoutRow{ID: p.ID, AffiliateID: p.AffiliateID, Amount: p.Amount, TransferredAt: p.TransferredAt,
			Reference: p.Reference, BankName: p.BankName, BankAccountMasked: p.BankAccountMasked,
			BankAccountHolder: p.BankAccountHolder, CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
		if err := tx.Create(&pr).Error; err != nil {
			return fmt.Errorf("insert payout: %w", err)
		}
		res := tx.Model(&commissionRow{}).Where("id IN ? AND status = ?", picked, string(CommissionUnpaid)).
			Updates(map[string]any{"status": string(CommissionPaid), "payout_id": p.ID, "updated_at": p.UpdatedAt})
		if res.Error != nil {
			return fmt.Errorf("mark commissions paid: %w", res.Error)
		}
		if int(res.RowsAffected) != len(picked) {
			return ErrCommissionChanged
		}
		return nil
	})
	if err != nil {
		return Payout{}, err
	}
	return p, nil
}

// ListPayouts returns the affiliate's payouts, newest transfer first.
func (r *GormRepository) ListPayouts(ctx context.Context, affiliateID string) ([]Payout, error) {
	var rows []payoutRow
	if err := r.db.WithContext(ctx).Where("affiliate_id = ?", affiliateID).Order("transferred_at DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("select payouts: %w", err)
	}
	out := make([]Payout, len(rows))
	for i, m := range rows {
		out[i] = Payout{ID: m.ID, AffiliateID: m.AffiliateID, Amount: m.Amount, TransferredAt: m.TransferredAt,
			Reference: m.Reference, BankName: m.BankName, BankAccountMasked: m.BankAccountMasked,
			BankAccountHolder: m.BankAccountHolder, CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
	}
	return out, nil
}

var _ Repository = (*GormRepository)(nil)
