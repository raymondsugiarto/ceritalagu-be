package affiliate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/mail"
	"github.com/yourorg/music-api/internal/module/audit"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

// wib is the zone shown in emails to affiliates.
var wib = time.FixedZone("WIB", 7*60*60)

// Service runs registration, settings and admin review of affiliates.
type Service struct {
	repo     Repository
	vouchers VoucherStore
	users    Users
	audit    Auditor
	mailer   mail.Sender
	orders   OrderRefs
	siteURL  string
	log      *slog.Logger
	now      func() time.Time
}

// NewService builds the service. siteURL (no trailing slash) is used for the share link.
func NewService(repo Repository, vouchers VoucherStore, users Users, auditor Auditor, mailer mail.Sender, siteURL string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{repo: repo, vouchers: vouchers, users: users, audit: auditor, mailer: mailer,
		siteURL: strings.TrimRight(siteURL, "/"), log: log, now: func() time.Time { return time.Now().UTC() }}
}

// Settings returns the saved program settings, or the defaults when none were saved.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st, err := s.repo.GetSettings(ctx)
	if errors.Is(err, ErrNotFound) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, apperror.Internal(err)
	}
	return st, nil
}

// SaveSettings validates and saves the program settings.
func (s *Service) SaveSettings(ctx context.Context, actorID string, in SettingsInput) (Settings, error) {
	if err := validatePercent(in.DefaultCommissionPercent, "default_commission_percent"); err != nil {
		return Settings{}, err
	}
	if in.DefaultDiscountAmount <= 0 {
		return Settings{}, apperror.BadRequest("Diskon default harus lebih dari 0.")
	}
	old, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	next := Settings{DefaultCommissionPercent: in.DefaultCommissionPercent, DefaultDiscountAmount: in.DefaultDiscountAmount, Enabled: old.Enabled}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if err := s.repo.SaveSettings(ctx, next, s.now()); err != nil {
		return Settings{}, apperror.Internal(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.settings_update", "setting", SettingKey, map[string]any{"from": old, "to": next})
	return next, nil
}

// Register creates the caller's affiliate application (status pending). A rejected user who applies
// again gets the same row back, reset to pending with the new details.
func (s *Service) Register(ctx context.Context, u user.User, in RegisterInput) (MeOutput, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return MeOutput{}, err
	}
	if !st.Enabled {
		return MeOutput{}, apperror.Forbidden("Pendaftaran afiliasi sedang ditutup.").WithReason(apperror.ReasonAffiliateClosed)
	}
	code := pricing.NormalizeCode(in.Code)
	number, err := validateRegistration(code, in.BankName, in.BankAccountNumber, in.BankAccountHolder)
	if err != nil {
		return MeOutput{}, err
	}
	now := s.now()
	existing, err := s.repo.GetByUser(ctx, u.ID)
	switch {
	case err == nil && existing.Status != StatusRejected:
		return MeOutput{}, existsErr()
	case err != nil && !errors.Is(err, ErrNotFound):
		return MeOutput{}, apperror.Internal(err)
	}
	if err := s.ensureCodeFree(ctx, code, existing.ID); err != nil {
		return MeOutput{}, err
	}
	a := Affiliate{ID: uuid.NewString(), UserID: u.ID, CreatedAt: now}
	reopen := err == nil
	if reopen {
		a = existing
	}
	a.RequestedCode, a.Status = code, StatusPending
	a.PromoChannel = strings.TrimSpace(in.PromoChannel)
	a.BankName, a.BankAccountNumber, a.BankAccountHolder = strings.TrimSpace(in.BankName), number, strings.TrimSpace(in.BankAccountHolder)
	a.BankUpdatedAt = &now
	a.CommissionPercent, a.VoucherID, a.ApprovedAt, a.ApprovedBy = nil, "", nil, ""
	a.UpdatedAt = now
	if reopen {
		err = s.repo.Reopen(ctx, a)
	} else {
		err = s.repo.Create(ctx, a)
	}
	if err != nil {
		return MeOutput{}, mapWriteErr(err)
	}
	action := "affiliate.register"
	if reopen {
		action = "affiliate.reapply"
	}
	s.record(ctx, "user", u.ID, action, "affiliate", a.ID, map[string]any{
		"code": code, "promo_channel": a.PromoChannel, "bank_name": a.BankName, "bank_account": MaskAccount(number)})
	return s.toMe(a, code), nil
}

// UpdateBank changes the caller's bank details and emails them about it.
func (s *Service) UpdateBank(ctx context.Context, u user.User, in UpdateBankInput) (MeOutput, error) {
	number, err := validateBank(in.BankName, in.BankAccountNumber, in.BankAccountHolder)
	if err != nil {
		return MeOutput{}, err
	}
	a, err := s.repo.GetByUser(ctx, u.ID)
	if errors.Is(err, ErrNotFound) {
		return MeOutput{}, apperror.NotFound("Kamu belum terdaftar sebagai afiliasi.")
	}
	if err != nil {
		return MeOutput{}, apperror.Internal(err)
	}
	now := s.now()
	oldMasked := MaskAccount(a.BankAccountNumber)
	oldBank := a.BankName
	a.BankName, a.BankAccountNumber, a.BankAccountHolder = strings.TrimSpace(in.BankName), number, strings.TrimSpace(in.BankAccountHolder)
	a.BankUpdatedAt, a.UpdatedAt = &now, now
	if err := s.repo.UpdateBank(ctx, a); err != nil {
		return MeOutput{}, mapWriteErr(err)
	}
	masked := MaskAccount(number)
	s.record(ctx, "user", u.ID, "affiliate.update_bank", "affiliate", a.ID, map[string]any{
		"from": map[string]any{"bank_name": oldBank, "bank_account": oldMasked},
		"to":   map[string]any{"bank_name": a.BankName, "bank_account": masked, "bank_account_holder": a.BankAccountHolder}})
	s.notifyBankChange(ctx, u, a, masked, now)
	return s.toMe(a, s.codeOf(ctx, a)), nil
}

// AdminList returns the affiliates with status (all when empty), newest first.
func (s *Service) AdminList(ctx context.Context, status Status) ([]AdminAffiliateOutput, error) {
	if status != "" && !status.Valid() {
		return nil, apperror.BadRequest("Status tidak dikenal.")
	}
	rows, err := s.repo.List(ctx, status)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AdminAffiliateOutput, len(rows))
	for i, a := range rows {
		o, _ := s.adminOutput(ctx, a, st)
		t, err := s.repo.CommissionTotals(ctx, a.ID) // one query per row: fine at this scale
		if err != nil {
			return nil, apperror.Internal(err)
		}
		o.Totals = &t
		out[i] = o
	}
	return out, nil
}

// AdminGet returns one affiliate with the owner's contact details.
func (s *Service) AdminGet(ctx context.Context, id string) (AdminAffiliateDetail, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return AdminAffiliateDetail{}, err
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return AdminAffiliateDetail{}, err
	}
	o, u := s.adminOutput(ctx, a, st)
	t, err := s.repo.CommissionTotals(ctx, a.ID)
	if err != nil {
		return AdminAffiliateDetail{}, apperror.Internal(err)
	}
	o.Totals = &t
	d := AdminAffiliateDetail{AdminAffiliateOutput: o, UserPhone: u.Phone, Commissions: []AdminCommission{}, Payouts: []AdminPayout{}}
	cs, err := s.repo.ListCommissions(ctx, a.ID, 0)
	if err != nil {
		return AdminAffiliateDetail{}, apperror.Internal(err)
	}
	refs := s.invoiceRefs(ctx, cs)
	for _, c := range cs {
		d.Commissions = append(d.Commissions, AdminCommission{ID: c.ID, Date: c.CreatedAt, AmountPaid: c.OrderAmount,
			Commission: c.CommissionAmount, Percent: c.CommissionPercent, Status: c.Status, VoidReason: c.VoidReason,
			PayoutID: c.PayoutID, OrderID: c.PaymentOrderID, InvoiceNumber: refs[c.PaymentOrderID]})
	}
	ps, err := s.repo.ListPayouts(ctx, a.ID)
	if err != nil {
		return AdminAffiliateDetail{}, apperror.Internal(err)
	}
	for i, p := range ps {
		d.Payouts = append(d.Payouts, AdminPayout{ID: p.ID, Amount: p.Amount, TransferredAt: p.TransferredAt, Reference: p.Reference,
			BankName: p.BankName, BankAccountMasked: p.BankAccountMasked, BankAccountHolder: p.BankAccountHolder})
		if i == 0 { // newest transfer first
			at := p.TransferredAt
			d.LastPayoutAt = &at
		}
	}
	return d, nil
}

// OrderRefs looks up invoice numbers by payment order ID (payment.GormRepository). Optional: without
// it the admin detail simply has no invoice numbers.
type OrderRefs interface {
	InvoiceNumbers(ctx context.Context, orderIDs []string) (map[string]string, error)
}

// WithOrderRefs lets the admin detail show each commission's invoice number.
func (s *Service) WithOrderRefs(r OrderRefs) *Service {
	s.orders = r
	return s
}

// invoiceRefs returns order ID -> invoice number for cs; a failed lookup is logged and yields none.
func (s *Service) invoiceRefs(ctx context.Context, cs []Commission) map[string]string {
	if s.orders == nil || len(cs) == 0 {
		return nil
	}
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.PaymentOrderID
	}
	m, err := s.orders.InvoiceNumbers(ctx, ids)
	if err != nil {
		s.log.WarnContext(ctx, "affiliate invoice lookup failed", "error", err)
		return nil
	}
	return m
}

// Approve activates a pending affiliate and creates its voucher in one transaction. The code, the
// percent and the discount default to the requested code and the program settings.
func (s *Service) Approve(ctx context.Context, actorID, id string, in ApproveInput) (AdminAffiliateOutput, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return AdminAffiliateOutput{}, err
	}
	if a.Status != StatusPending {
		return AdminAffiliateOutput{}, apperror.Conflict("Hanya pendaftar yang menunggu yang bisa disetujui.")
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return AdminAffiliateOutput{}, err
	}
	code := a.RequestedCode
	if c := pricing.NormalizeCode(in.Code); c != "" {
		code = c
	}
	if !codePattern.MatchString(code) {
		return AdminAffiliateOutput{}, codeFormatErr()
	}
	if in.CommissionPercent != nil {
		if err := validatePercent(*in.CommissionPercent, "commission_percent"); err != nil {
			return AdminAffiliateOutput{}, err
		}
	}
	discount := st.DefaultDiscountAmount
	if in.DiscountAmount != nil {
		discount = *in.DiscountAmount
	}
	if discount <= 0 {
		return AdminAffiliateOutput{}, apperror.BadRequest("Diskon harus lebih dari 0.")
	}
	if err := s.ensureCodeFree(ctx, code, a.ID); err != nil {
		return AdminAffiliateOutput{}, err
	}
	now := s.now()
	v := pricing.Voucher{ID: uuid.NewString(), Code: code, DiscountAmount: discount, Quota: 0,
		Type: pricing.VoucherAffiliate, AffiliateID: a.ID, IsActive: true, IsPublic: false, CreatedAt: now, UpdatedAt: now}
	a.Status, a.RequestedCode, a.VoucherID = StatusActive, code, v.ID
	if in.CommissionPercent != nil {
		p := *in.CommissionPercent
		a.CommissionPercent = &p
	}
	a.ApprovedAt, a.ApprovedBy, a.UpdatedAt = &now, actorID, now
	if err := s.repo.Approve(ctx, a, v); err != nil {
		return AdminAffiliateOutput{}, mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.approve", "affiliate", a.ID, map[string]any{
		"code": code, "commission_percent": a.Percent(st), "discount_amount": discount, "voucher_id": v.ID})
	o, _ := s.adminOutput(ctx, a, st)
	return o, nil
}

// Reject turns a pending application down, keeping note for the admin.
func (s *Service) Reject(ctx context.Context, actorID, id, note string) error {
	a, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if a.Status != StatusPending {
		return apperror.Conflict("Hanya pendaftar yang menunggu yang bisa ditolak.")
	}
	a.Status, a.Note, a.UpdatedAt = StatusRejected, strings.TrimSpace(note), s.now()
	if err := s.repo.Reject(ctx, a); err != nil {
		return mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.reject", "affiliate", a.ID, map[string]any{"note": a.Note})
	return nil
}

// Suspend switches an active affiliate and its voucher off. Earned commissions stay payable.
func (s *Service) Suspend(ctx context.Context, actorID, id, note string) error {
	a, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if a.Status != StatusActive || a.VoucherID == "" {
		return apperror.Conflict("Hanya afiliasi yang aktif yang bisa dinonaktifkan.")
	}
	a.Status, a.Note, a.UpdatedAt = StatusSuspended, strings.TrimSpace(note), s.now()
	if err := s.repo.Suspend(ctx, a, a.VoucherID); err != nil {
		return mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.suspend", "affiliate", a.ID, map[string]any{"note": a.Note, "voucher_id": a.VoucherID})
	return nil
}

// AdminUpdate changes the fields that are set: the commission percent, the voucher discount, the note.
func (s *Service) AdminUpdate(ctx context.Context, actorID, id string, in AdminUpdateInput) (AdminAffiliateOutput, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return AdminAffiliateOutput{}, err
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return AdminAffiliateOutput{}, err
	}
	if in.CommissionPercent != nil {
		if err := validatePercent(*in.CommissionPercent, "commission_percent"); err != nil {
			return AdminAffiliateOutput{}, err
		}
	}
	if in.DiscountAmount != nil && *in.DiscountAmount <= 0 {
		return AdminAffiliateOutput{}, apperror.BadRequest("Diskon harus lebih dari 0.")
	}
	changed := map[string]any{}
	now := s.now()
	if in.DiscountAmount != nil {
		if a.VoucherID == "" {
			return AdminAffiliateOutput{}, apperror.Conflict("Diskon baru bisa diatur setelah afiliasi disetujui.")
		}
		v, err := s.vouchers.GetVoucher(ctx, a.VoucherID)
		if err != nil {
			return AdminAffiliateOutput{}, voucherErr(err)
		}
		if v.DiscountAmount != *in.DiscountAmount {
			changed["discount_amount"] = map[string]any{"from": v.DiscountAmount, "to": *in.DiscountAmount}
			if err := s.vouchers.SetVoucherDiscount(ctx, v.ID, *in.DiscountAmount, now); err != nil {
				return AdminAffiliateOutput{}, voucherErr(err)
			}
		}
	}
	var f AdminFields
	if in.CommissionPercent != nil && (a.CommissionPercent == nil || *a.CommissionPercent != *in.CommissionPercent) {
		changed["commission_percent"] = map[string]any{"from": percentOrNil(a.CommissionPercent), "to": *in.CommissionPercent}
		p := *in.CommissionPercent
		a.CommissionPercent, f.CommissionPercent = &p, &p
	}
	if in.Note != nil && strings.TrimSpace(*in.Note) != a.Note {
		n := strings.TrimSpace(*in.Note)
		a.Note, f.Note = n, &n
		changed["note"] = n
	}
	if f.CommissionPercent != nil || f.Note != nil {
		a.UpdatedAt = now
		if err := s.repo.UpdateAdmin(ctx, a.ID, f, now); err != nil {
			return AdminAffiliateOutput{}, mapWriteErr(err)
		}
	}
	if len(changed) > 0 {
		s.record(ctx, "admin", actorID, "affiliate.update", "affiliate", a.ID, changed)
	}
	o, _ := s.adminOutput(ctx, a, st)
	return o, nil
}

// RevealAccount returns the full bank account number and records that the admin looked at it.
func (s *Service) RevealAccount(ctx context.Context, actorID, id string) (string, error) {
	a, err := s.get(ctx, id)
	if err != nil {
		return "", err
	}
	s.record(ctx, "admin", actorID, "affiliate.reveal_account", "affiliate", a.ID, map[string]any{"bank_account": MaskAccount(a.BankAccountNumber)})
	return a.BankAccountNumber, nil
}

func (s *Service) get(ctx context.Context, id string) (Affiliate, error) {
	a, err := s.repo.GetByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Affiliate{}, apperror.NotFound("Afiliasi tidak ditemukan.")
	}
	if err != nil {
		return Affiliate{}, apperror.Internal(err)
	}
	return a, nil
}

// ensureCodeFree fails with affiliate_code_taken when a live voucher or another non-rejected
// affiliate's requested code already uses code (selfID is the affiliate being checked). The
// repository re-checks under a lock when it writes.
func (s *Service) ensureCodeFree(ctx context.Context, code, selfID string) error {
	_, err := s.vouchers.VoucherByCode(ctx, code)
	switch {
	case err == nil:
		return codeTakenErr()
	case !errors.Is(err, pricing.ErrNotFound):
		return apperror.Internal(err)
	}
	rows, err := s.repo.List(ctx, "")
	if err != nil {
		return apperror.Internal(err)
	}
	for _, o := range rows {
		if o.ID != selfID && o.Status != StatusRejected && o.RequestedCode == code {
			return codeTakenErr()
		}
	}
	return nil
}

func (s *Service) codeOf(ctx context.Context, a Affiliate) string {
	if a.VoucherID != "" {
		if v, err := s.vouchers.GetVoucher(ctx, a.VoucherID); err == nil {
			return v.Code
		}
	}
	return a.RequestedCode
}

func (s *Service) toMe(a Affiliate, code string) MeOutput {
	o := MeOutput{ID: a.ID, Status: a.Status, Code: code, PromoChannel: a.PromoChannel, BankName: a.BankName,
		BankAccountMasked: MaskAccount(a.BankAccountNumber), BankAccountHolder: a.BankAccountHolder,
		BankUpdatedAt: a.BankUpdatedAt, CreatedAt: a.CreatedAt, Commissions: []MeCommission{}, Payouts: []MePayout{}}
	if a.Status == StatusActive && s.siteURL != "" {
		o.Link = s.siteURL + "/?kode=" + url.QueryEscape(code)
	}
	return o
}

// adminOutput maps a for the admin. It also returns the owner (zero User when the lookup fails).
func (s *Service) adminOutput(ctx context.Context, a Affiliate, st Settings) (AdminAffiliateOutput, user.User) {
	u, err := s.users.GetByID(ctx, a.UserID)
	if err != nil {
		s.log.WarnContext(ctx, "affiliate owner lookup failed", "affiliate_id", a.ID, "user_id", a.UserID, "error", err)
	}
	code, discount := a.RequestedCode, int64(0)
	if a.VoucherID != "" {
		if v, err := s.vouchers.GetVoucher(ctx, a.VoucherID); err == nil {
			code, discount = v.Code, v.DiscountAmount
		}
	}
	return AdminAffiliateOutput{ID: a.ID, UserID: a.UserID, UserName: u.Name, UserEmail: u.Email, Status: a.Status,
		Code: code, CommissionPercent: a.CommissionPercent, EffectivePercent: a.Percent(st), DiscountAmount: discount,
		PromoChannel: a.PromoChannel, BankName: a.BankName, BankAccountMasked: MaskAccount(a.BankAccountNumber),
		BankAccountHolder: a.BankAccountHolder, BankUpdatedAt: a.BankUpdatedAt, Note: a.Note, VoucherID: a.VoucherID,
		ApprovedAt: a.ApprovedAt, CreatedAt: a.CreatedAt}, u
}

// notifyBankChange emails the affiliate that the bank details changed. A failure is logged only.
func (s *Service) notifyBankChange(ctx context.Context, u user.User, a Affiliate, masked string, at time.Time) {
	if u.Email == "" {
		return
	}
	text := fmt.Sprintf("Halo %s,\n\nRekening afiliasi Cerita Lagu kamu baru saja diubah.\n\n"+
		"Bank: %s\nNomor rekening: %s\nAtas nama: %s\nWaktu: %s\n\n"+
		"Kalau bukan kamu yang mengubahnya, segera hubungi kami.\n\nSalam,\nCerita Lagu",
		u.Name, a.BankName, masked, a.BankAccountHolder, at.In(wib).Format("2 Jan 2006 15:04")+" WIB")
	err := s.mailer.Send(ctx, mail.Message{To: u.Email, Subject: "Rekening afiliasi Cerita Lagu kamu diubah", Text: text})
	if err != nil {
		s.log.ErrorContext(ctx, "affiliate bank change email failed", "affiliate_id", a.ID, "error", err)
	}
}

func (s *Service) record(ctx context.Context, actorType, actorID, action, entity, id string, diff map[string]any) {
	err := s.audit.Record(ctx, audit.Entry{ActorType: actorType, ActorID: actorID, Action: action,
		EntityType: entity, EntityID: id, Diff: diff})
	if err != nil {
		s.log.ErrorContext(ctx, "audit log write failed", "action", action, "entity_id", id, "error", err)
	}
}

func validateRegistration(code, bankName, number, holder string) (string, error) {
	if !codePattern.MatchString(code) {
		return "", codeFormatErr()
	}
	return validateBank(bankName, number, holder)
}

// validateBank checks the bank fields and returns the account number without spaces or dashes.
func validateBank(bankName, number, holder string) (string, error) {
	var details []apperror.ErrorDetail
	if strings.TrimSpace(bankName) == "" {
		details = append(details, apperror.ErrorDetail{Field: "bank_name", Message: "wajib diisi"})
	}
	if strings.TrimSpace(holder) == "" {
		details = append(details, apperror.ErrorDetail{Field: "bank_account_holder", Message: "wajib diisi"})
	}
	number = strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(number))
	if len(number) < 5 || len(number) > 25 || strings.Trim(number, "0123456789") != "" {
		details = append(details, apperror.ErrorDetail{Field: "bank_account_number", Message: "5-25 angka"})
	}
	if len(details) > 0 {
		return "", apperror.Validation(details)
	}
	return number, nil
}

func validatePercent(p int, field string) error {
	if p < 0 || p > 100 {
		return apperror.BadRequest(fmt.Sprintf("%s harus antara 0 dan 100.", field))
	}
	return nil
}

func percentOrNil(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func codeFormatErr() error {
	return apperror.Validation([]apperror.ErrorDetail{{Field: "code", Message: "3-30 karakter: huruf, angka, - atau _ (mis. RINA)"}})
}

func codeTakenErr() error {
	return apperror.Conflict("Kode ini sudah dipakai, pilih kode lain.").WithReason(apperror.ReasonAffiliateCodeTaken)
}

func existsErr() error {
	return apperror.Conflict("Kamu sudah terdaftar sebagai afiliasi.").WithReason(apperror.ReasonAffiliateExists)
}

func voucherErr(err error) error {
	if errors.Is(err, pricing.ErrNotFound) {
		return apperror.NotFound("Voucher afiliasi tidak ditemukan.")
	}
	return apperror.Internal(err)
}

// mapWriteErr turns the repository's race-detecting errors into client errors.
func mapWriteErr(err error) error {
	switch {
	case errors.Is(err, ErrCodeTaken):
		return codeTakenErr()
	case errors.Is(err, ErrAlreadyRegistered):
		return existsErr()
	case errors.Is(err, ErrStatusChanged):
		return apperror.Conflict("Status afiliasi sudah berubah, muat ulang halaman.")
	case errors.Is(err, ErrNotFound):
		return apperror.NotFound("Afiliasi tidak ditemukan.")
	case errors.Is(err, pricing.ErrNotFound):
		return apperror.NotFound("Voucher afiliasi tidak ditemukan.")
	}
	return apperror.Internal(err)
}
