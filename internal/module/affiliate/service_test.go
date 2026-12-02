package affiliate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/mail"
	"github.com/yourorg/music-api/internal/module/audit"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

// memRepo is an in-memory Repository that also plays the voucher store, so Approve/Suspend touch both
// like the real transaction does.
type memRepo struct {
	mu          sync.Mutex
	rows        map[string]Affiliate
	vouchers    map[string]pricing.Voucher
	settings    *Settings
	commissions map[string]Commission
	payouts     map[string]Payout
	onWrite     func() // runs at the start of every write, outside the lock
}

func newMemRepo() *memRepo {
	return &memRepo{rows: map[string]Affiliate{}, vouchers: map[string]pricing.Voucher{},
		commissions: map[string]Commission{}, payouts: map[string]Payout{}}
}

func (m *memRepo) GetByID(_ context.Context, id string) (Affiliate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.rows[id]
	if !ok {
		return Affiliate{}, ErrNotFound
	}
	return a, nil
}
func (m *memRepo) List(_ context.Context, status Status) ([]Affiliate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Affiliate
	for _, a := range m.rows {
		if status == "" || a.Status == status {
			out = append(out, a)
		}
	}
	return out, nil
}
func (m *memRepo) codeTakenLocked(code, exceptID string) bool {
	for _, v := range m.vouchers {
		if v.Code == code {
			return true
		}
	}
	for _, a := range m.rows {
		if a.ID != exceptID && a.Status != StatusRejected && a.RequestedCode == code {
			return true
		}
	}
	return false
}
func (m *memRepo) usernameTakenLocked(username, exceptID string) bool {
	for _, a := range m.rows {
		if a.ID != exceptID && a.Status != StatusRejected && a.Username == username {
			return true
		}
	}
	return false
}
func (m *memRepo) ListByUsername(_ context.Context, username string) ([]Affiliate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Affiliate
	for _, a := range m.rows {
		if a.Username == username {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// Create re-checks the username and the code under the mutex, which stands in for the advisory lock.
func (m *memRepo) Create(_ context.Context, a Affiliate) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usernameTakenLocked(a.Username, "") {
		return ErrUsernameTaken
	}
	if m.codeTakenLocked(a.RequestedCode, "") {
		return ErrCodeTaken
	}
	m.rows[a.ID] = a
	return nil
}
func (m *memRepo) SetPassword(_ context.Context, id, hash string, at time.Time) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[id]
	if !ok {
		return ErrNotFound
	}
	cur.PasswordHash, cur.PasswordChangedAt, cur.UpdatedAt = hash, &at, at
	m.rows[id] = cur
	return nil
}

// guardLocked simulates the repository's conditional UPDATE ... WHERE status = from; onWrite lets a
// test change the row between the service's read and the write (a concurrent admin).
func (m *memRepo) guardLocked(id string, from Status) error {
	if m.rows[id].Status != from {
		return ErrStatusChanged
	}
	return nil
}
func (m *memRepo) hook() {
	if m.onWrite != nil {
		m.onWrite()
	}
}
func (m *memRepo) Reopen(_ context.Context, a Affiliate) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usernameTakenLocked(a.Username, a.ID) {
		return ErrUsernameTaken
	}
	if m.codeTakenLocked(a.RequestedCode, a.ID) {
		return ErrCodeTaken
	}
	if err := m.guardLocked(a.ID, StatusRejected); err != nil {
		return err
	}
	cur := m.rows[a.ID]
	cur.Name, cur.Email, cur.Phone = a.Name, a.Email, a.Phone
	cur.Status, cur.RequestedCode, cur.CommissionPercent, cur.PromoChannel = a.Status, a.RequestedCode, nil, a.PromoChannel
	cur.BankName, cur.BankAccountNumber, cur.BankAccountHolder = a.BankName, a.BankAccountNumber, a.BankAccountHolder
	cur.BankUpdatedAt, cur.VoucherID, cur.ApprovedAt, cur.ApprovedBy, cur.UpdatedAt = a.BankUpdatedAt, "", nil, "", a.UpdatedAt
	m.rows[a.ID] = cur
	return nil
}
func (m *memRepo) UpdateBank(_ context.Context, a Affiliate) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[a.ID]
	if !ok {
		return ErrNotFound
	}
	cur.BankName, cur.BankAccountNumber, cur.BankAccountHolder = a.BankName, a.BankAccountNumber, a.BankAccountHolder
	cur.BankUpdatedAt, cur.UpdatedAt = a.BankUpdatedAt, a.UpdatedAt
	m.rows[a.ID] = cur
	return nil
}
func (m *memRepo) UpdateAdmin(_ context.Context, id string, f AdminFields, at time.Time) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[id]
	if !ok {
		return ErrNotFound
	}
	if f.CommissionPercent != nil {
		p := *f.CommissionPercent
		cur.CommissionPercent = &p
	}
	if f.Note != nil {
		cur.Note = *f.Note
	}
	cur.UpdatedAt = at
	m.rows[id] = cur
	return nil
}
func (m *memRepo) Reject(_ context.Context, a Affiliate) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.guardLocked(a.ID, StatusPending); err != nil {
		return err
	}
	cur := m.rows[a.ID]
	cur.Status, cur.Note, cur.UpdatedAt = StatusRejected, a.Note, a.UpdatedAt
	m.rows[a.ID] = cur
	return nil
}
func (m *memRepo) Approve(_ context.Context, a Affiliate, v pricing.Voucher) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.vouchers {
		if x.Code == v.Code {
			return ErrCodeTaken
		}
	}
	if err := m.guardLocked(a.ID, StatusPending); err != nil {
		return err
	}
	cur := m.rows[a.ID]
	cur.Status, cur.RequestedCode, cur.CommissionPercent, cur.VoucherID = StatusActive, a.RequestedCode, a.CommissionPercent, a.VoucherID
	cur.ApprovedAt, cur.ApprovedBy, cur.UpdatedAt = a.ApprovedAt, a.ApprovedBy, a.UpdatedAt
	m.rows[a.ID] = cur
	m.vouchers[v.ID] = v
	return nil
}
func (m *memRepo) Suspend(_ context.Context, a Affiliate, voucherID string) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.guardLocked(a.ID, StatusActive); err != nil {
		return err
	}
	v, ok := m.vouchers[voucherID]
	if !ok {
		return pricing.ErrNotFound
	}
	v.IsActive = false
	m.vouchers[voucherID] = v
	cur := m.rows[a.ID]
	cur.Status, cur.Note, cur.UpdatedAt = StatusSuspended, a.Note, a.UpdatedAt
	m.rows[a.ID] = cur
	return nil
}
func (m *memRepo) GetSettings(context.Context) (Settings, error) {
	if m.settings == nil {
		return Settings{}, ErrNotFound
	}
	return *m.settings, nil
}
func (m *memRepo) SaveSettings(_ context.Context, s Settings, _ time.Time) error {
	m.settings = &s
	return nil
}

// VoucherStore side.
func (m *memRepo) VoucherByCode(_ context.Context, code string) (pricing.Voucher, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vouchers {
		if v.Code == code {
			return v, nil
		}
	}
	return pricing.Voucher{}, pricing.ErrNotFound
}
func (m *memRepo) GetVoucher(_ context.Context, id string) (pricing.Voucher, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vouchers[id]
	if !ok {
		return pricing.Voucher{}, pricing.ErrNotFound
	}
	return v, nil
}
func (m *memRepo) SetVoucherDiscount(_ context.Context, id string, amount int64, at time.Time) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.vouchers[id]
	if !ok {
		return pricing.ErrNotFound
	}
	v.DiscountAmount, v.UpdatedAt = amount, at
	m.vouchers[id] = v
	return nil
}

type fakeUsers map[string]user.User

func (f fakeUsers) GetByID(_ context.Context, id string) (user.User, error) {
	u, ok := f[id]
	if !ok {
		return user.User{}, user.ErrNotFound
	}
	return u, nil
}

type fakeAudit struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (f *fakeAudit) Record(_ context.Context, e audit.Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	return nil
}
func (f *fakeAudit) last(action string) (audit.Entry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.entries) - 1; i >= 0; i-- {
		if f.entries[i].Action == action {
			return f.entries[i], true
		}
	}
	return audit.Entry{}, false
}

type fakeMailer struct {
	msgs []mail.Message
	err  error
}

func (f *fakeMailer) Send(_ context.Context, m mail.Message) error {
	f.msgs = append(f.msgs, m)
	return f.err
}

type rig struct {
	svc    *Service
	repo   *memRepo
	audit  *fakeAudit
	mailer *fakeMailer
	signer *Signer
	rina   user.User
}

func newRig(t *testing.T) *rig {
	t.Helper()
	repo := newMemRepo()
	rina := user.User{ID: "u-rina", Name: "Rina S.", Email: "rina@example.com", Phone: "0812"}
	r := &rig{repo: repo, audit: &fakeAudit{}, mailer: &fakeMailer{}, rina: rina,
		signer: NewSigner("test-master-key", 30*24*time.Hour)}
	r.svc = NewService(repo, repo, fakeUsers{rina.ID: rina, "u-budi": {ID: "u-budi", Name: "Budi", Email: "budi@example.com"}},
		r.audit, r.mailer, r.signer, "https://ceritalagu.test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

func wantErr(t *testing.T, err error, status int, reason string) {
	t.Helper()
	var ae *apperror.Error
	if !errors.As(err, &ae) {
		t.Fatalf("want apperror %d/%s, got %v", status, reason, err)
	}
	if ae.Status != status || ae.Reason != reason {
		t.Fatalf("want %d/%q, got %d/%q (%s)", status, reason, ae.Status, ae.Reason, ae.Message)
	}
}

func TestApprove_CreatesAffiliateVoucher(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	out, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusActive || out.Code != "RINA" || out.DiscountAmount != 15000 || out.VoucherID == "" {
		t.Fatalf("out: %+v", out)
	}
	v, err := r.repo.GetVoucher(ctx, out.VoucherID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Type != pricing.VoucherAffiliate || v.AffiliateID != me.ID || v.Quota != 0 || !v.ExpiresAt.IsZero() ||
		v.IsPublic || !v.IsActive || v.DiscountAmount != 15000 || v.Code != "RINA" {
		t.Fatalf("voucher: %+v", v)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	if a.Status != StatusActive || a.VoucherID != v.ID || a.ApprovedBy != "admin1" || a.ApprovedAt == nil || a.CommissionPercent != nil {
		t.Fatalf("affiliate: %+v", a)
	}
	if out.EffectivePercent != 20 {
		t.Fatalf("effective percent: %d", out.EffectivePercent)
	}
}

func TestApprove_UsesOverrides(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	pct, disc := 15, int64(5000)
	out, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{Code: "rina15", CommissionPercent: &pct, DiscountAmount: &disc})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	v, _ := r.repo.GetVoucher(ctx, out.VoucherID)
	if a.CommissionPercent == nil || *a.CommissionPercent != 15 || v.DiscountAmount != 5000 || v.Code != "RINA15" {
		t.Fatalf("affiliate %+v voucher %+v", a, v)
	}
}

func TestApprove_RejectsBadInput(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	bad := 31
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{CommissionPercent: &bad}); err == nil {
		t.Fatal("percent 31 accepted")
	}
	zero := int64(0)
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{DiscountAmount: &zero}); err == nil {
		t.Fatal("discount 0 accepted")
	}
	// a manual voucher took the code after registration
	r.repo.vouchers["m"] = pricing.Voucher{ID: "m", Code: "RINA", Type: pricing.VoucherManual}
	_, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	wantErr(t, err, http.StatusConflict, apperror.ReasonAffiliateCodeTaken)
	a, _ := r.repo.GetByID(ctx, me.ID)
	if a.Status != StatusPending {
		t.Fatalf("status after failed approve: %s", a.Status)
	}
}

func TestApprove_OnlyPending(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	_, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusConflict {
		t.Fatalf("second approve: %v", err)
	}
}

func TestSuspend_DeactivatesVoucher(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	out, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Suspend(ctx, "admin1", me.ID, "spam"); err != nil {
		t.Fatal(err)
	}
	v, _ := r.repo.GetVoucher(ctx, out.VoucherID)
	a, _ := r.repo.GetByID(ctx, me.ID)
	if v.IsActive || a.Status != StatusSuspended || a.Note != "spam" {
		t.Fatalf("voucher %+v affiliate %+v", v, a)
	}
}

func TestSuspend_OnlyActive(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	if err := r.svc.Suspend(context.Background(), "admin1", me.ID, ""); err == nil {
		t.Fatal("suspended a pending affiliate")
	}
}

func TestUpdateBank_EmailsAndMasks(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	r.mailer.msgs = nil
	r.audit.entries = nil
	out, err := r.svc.UpdateBank(ctx, me, UpdateBankInput{BankName: "Mandiri", BankAccountNumber: "1234 5678 90", BankAccountHolder: "Rina Sari"})
	if err != nil {
		t.Fatal(err)
	}
	if out.BankAccountMasked != "•••• 7890" || out.BankUpdatedAt == nil {
		t.Fatalf("out: %+v", out)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	if a.BankName != "Mandiri" || a.BankAccountNumber != "1234567890" || a.BankUpdatedAt == nil {
		t.Fatalf("row: %+v", a)
	}
	if len(r.mailer.msgs) != 1 {
		t.Fatalf("mails: %d", len(r.mailer.msgs))
	}
	m := r.mailer.msgs[0]
	if m.To != "rina@example.com" || m.Subject != "Rekening afiliasi Cerita Lagu kamu diubah" ||
		!strings.Contains(m.Text, "Mandiri") || !strings.Contains(m.Text, "•••• 7890") || strings.Contains(m.Text, "1234567890") {
		t.Fatalf("mail: %+v", m)
	}
	e, ok := r.audit.last("affiliate.update_bank")
	if !ok || e.ActorType != "affiliate" || e.ActorID != me.ID {
		t.Fatalf("audit entry: %+v", e)
	}
	dump := fmt.Sprintf("%v", e.Diff)
	if !strings.Contains(dump, "•••• 7890") || strings.Contains(dump, "1234567890") {
		t.Fatalf("diff: %s", dump)
	}
}

func TestUpdateBank_MailFailureIsNotReturned(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	r.mailer.err = errors.New("smtp down")
	if _, err := r.svc.UpdateBank(context.Background(), me, UpdateBankInput{BankName: "BCA", BankAccountNumber: "5550001111", BankAccountHolder: "Rina"}); err != nil {
		t.Fatalf("mail failure leaked: %v", err)
	}
}

func TestUpdateBank_NoAffiliate(t *testing.T) {
	r := newRig(t)
	_, err := r.svc.UpdateBank(context.Background(), Affiliate{ID: "gone", Status: StatusActive}, UpdateBankInput{BankName: "BCA", BankAccountNumber: "5550001111", BankAccountHolder: "Rina"})
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
		t.Fatalf("want 404, got %v", err)
	}
}

func TestSettings_Defaults(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	s, err := r.svc.Settings(ctx)
	if err != nil || s != (Settings{DefaultCommissionPercent: 20, DefaultDiscountAmount: 15000, Enabled: true}) {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	_, err = r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 31, DefaultDiscountAmount: 10000, Enabled: boolPtr(true)})
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		t.Fatalf("percent 31: %v", err)
	}
	if _, err := r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 12, DefaultDiscountAmount: 0, Enabled: boolPtr(true)}); err == nil {
		t.Fatal("discount 0 accepted")
	}
	saved, err := r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 12, DefaultDiscountAmount: 7000, Enabled: boolPtr(false)})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := r.svc.Settings(ctx)
	if got != saved || got.DefaultCommissionPercent != 12 || got.Enabled {
		t.Fatalf("saved: %+v", got)
	}
	if _, ok := r.audit.last("affiliate.settings_update"); !ok {
		t.Fatal("settings change not audited")
	}
}

func TestAdminUpdate_ChangesPercentDiscountNote(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	out, _ := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	pct, disc, note := 20, int64(8000), "teman"
	got, err := r.svc.AdminUpdate(ctx, "admin1", me.ID, AdminUpdateInput{CommissionPercent: &pct, DiscountAmount: &disc, Note: &note})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := r.repo.GetVoucher(ctx, out.VoucherID)
	a, _ := r.repo.GetByID(ctx, me.ID)
	if v.DiscountAmount != 8000 || a.CommissionPercent == nil || *a.CommissionPercent != 20 || a.Note != "teman" || got.EffectivePercent != 20 {
		t.Fatalf("voucher %+v affiliate %+v out %+v", v, a, got)
	}
	bad := 31
	if _, err := r.svc.AdminUpdate(ctx, "admin1", me.ID, AdminUpdateInput{CommissionPercent: &bad}); err == nil {
		t.Fatal("percent 31 accepted")
	}
}

func TestRevealAccount_Audited(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	r.withBank(t, me.ID)
	n, err := r.svc.RevealAccount(ctx, "admin1", me.ID)
	if err != nil || n != "1234567890" {
		t.Fatalf("reveal: %q %v", n, err)
	}
	e, ok := r.audit.last("affiliate.reveal_account")
	if !ok || strings.Contains(fmt.Sprintf("%v", e.Diff), "1234567890") || e.EntityID != me.ID {
		t.Fatalf("audit: %+v", e)
	}
}

func TestAdminList_MasksAccountAndFiltersStatus(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	budi := r.signUp(t, "budi", "BUDI")
	r.withBank(t, me.ID)
	r.withBank(t, budi.ID)
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	all, err := r.svc.AdminList(ctx, "")
	if err != nil || len(all) != 2 {
		t.Fatalf("all: %v %v", all, err)
	}
	pending, _ := r.svc.AdminList(ctx, StatusPending)
	if len(pending) != 1 || pending[0].Code != "BUDI" || pending[0].Name != "Budi" || pending[0].Username != "budi" ||
		pending[0].Email != "budi@example.com" || pending[0].UserID != "" {
		t.Fatalf("pending: %+v", pending)
	}
	for _, o := range all {
		if strings.Contains(fmt.Sprintf("%+v", o), "1234567890") || o.BankAccountMasked != "•••• 7890" {
			t.Fatalf("unmasked: %+v", o)
		}
	}
	d, err := r.svc.AdminGet(ctx, me.ID)
	if err != nil || d.Phone != me.Phone || d.Username != "rina" || d.DiscountAmount != 15000 {
		t.Fatalf("detail: %+v %v", d, err)
	}
	if _, err := r.svc.AdminList(ctx, "bogus"); err == nil {
		t.Fatal("bogus status accepted")
	}
}

func TestMaskAccount(t *testing.T) {
	for in, want := range map[string]string{"1234567890": "•••• 7890", "123": "••••", "": ""} {
		if got := MaskAccount(in); got != want {
			t.Errorf("MaskAccount(%q) = %q, want %q", in, got, want)
		}
	}
}

// setStatus changes a row behind the service's back, like a concurrent admin would.
func (m *memRepo) setStatus(id string, st Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.rows[id]
	a.Status = st
	m.rows[id] = a
}

func conflictMsg(t *testing.T, err error) {
	t.Helper()
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusConflict || !strings.Contains(ae.Message, "Status afiliasi sudah berubah") {
		t.Fatalf("want status-changed 409, got %v", err)
	}
}

func TestApprove_AfterRejectConflicts(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	r.repo.onWrite = func() { r.repo.onWrite = nil; r.repo.setStatus(me.ID, StatusRejected) }
	_, err := r.svc.Approve(context.Background(), "admin1", me.ID, ApproveInput{})
	conflictMsg(t, err)
	if len(r.repo.vouchers) != 0 {
		t.Fatalf("voucher created for a rejected affiliate: %+v", r.repo.vouchers)
	}
	if a, _ := r.repo.GetByID(context.Background(), me.ID); a.Status != StatusRejected || a.VoucherID != "" {
		t.Fatalf("row: %+v", a)
	}
}

func TestApprove_Twice_SecondConflicts(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	// the second approve (other code) read the row while it was still pending
	r.repo.onWrite = func() {
		r.repo.onWrite = nil
		if _, err := r.svc.Approve(ctx, "admin2", me.ID, ApproveInput{Code: "RINA1"}); err != nil {
			t.Errorf("first approve: %v", err)
		}
	}
	_, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{Code: "RINA2"})
	conflictMsg(t, err)
	if len(r.repo.vouchers) != 1 {
		t.Fatalf("want exactly one voucher, got %d", len(r.repo.vouchers))
	}
}

func TestReject_AfterApproveConflicts(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	r.repo.onWrite = func() { r.repo.onWrite = nil; r.repo.setStatus(me.ID, StatusActive) }
	conflictMsg(t, r.svc.Reject(context.Background(), "admin1", me.ID, "x"))
	if a, _ := r.repo.GetByID(context.Background(), me.ID); a.Status != StatusActive {
		t.Fatalf("status: %s", a.Status)
	}
}

func TestSuspend_WhenAlreadySuspendedConflicts(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	r.repo.onWrite = func() { r.repo.onWrite = nil; r.repo.setStatus(me.ID, StatusSuspended) }
	conflictMsg(t, r.svc.Suspend(ctx, "admin1", me.ID, "x"))
}

func TestUpdateBank_DoesNotTouchStatus(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	// admin suspends between UpdateBank's read and write
	r.repo.onWrite = func() {
		r.repo.onWrite = nil
		if err := r.svc.Suspend(ctx, "admin1", me.ID, "x"); err != nil {
			t.Errorf("suspend: %v", err)
		}
	}
	if _, err := r.svc.UpdateBank(ctx, me, UpdateBankInput{BankName: "BNI", BankAccountNumber: "5550001111", BankAccountHolder: "Rina"}); err != nil {
		t.Fatal(err)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	v, _ := r.repo.GetVoucher(ctx, a.VoucherID)
	if a.Status != StatusSuspended || v.IsActive || a.BankName != "BNI" {
		t.Fatalf("affiliate %+v voucher %+v", a, v)
	}
}

func TestAdminUpdate_DoesNotTouchStatus(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	r.repo.onWrite = func() {
		r.repo.onWrite = nil
		if err := r.svc.Suspend(ctx, "admin2", me.ID, "x"); err != nil {
			t.Errorf("suspend: %v", err)
		}
	}
	pct := 25
	if _, err := r.svc.AdminUpdate(ctx, "admin1", me.ID, AdminUpdateInput{CommissionPercent: &pct}); err != nil {
		t.Fatal(err)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	if a.Status != StatusSuspended || a.Note != "x" || a.CommissionPercent == nil || *a.CommissionPercent != 25 {
		t.Fatalf("affiliate %+v", a)
	}
}

// Commission side. The mutex stands in for the affiliate row lock + the transaction.

func (m *memRepo) CreateCommissionOnce(_ context.Context, c Commission) (bool, error) {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[c.AffiliateID]; !ok {
		return false, ErrNotFound
	}
	for _, x := range m.commissions {
		if x.PaymentOrderID == c.PaymentOrderID { // any status: void rows are not re-earned
			return false, nil
		}
	}
	m.commissions[c.ID] = c
	return true, nil
}
func (m *memRepo) GetCommission(_ context.Context, id string) (Commission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.commissions[id]
	if !ok {
		return Commission{}, ErrNotFound
	}
	return c, nil
}
func (m *memRepo) ListCommissions(_ context.Context, affiliateID string, limit int) ([]Commission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Commission
	for _, c := range m.commissions {
		if c.AffiliateID == affiliateID {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (m *memRepo) CommissionTotals(_ context.Context, affiliateID string) (Totals, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var t Totals
	for _, c := range m.commissions {
		if c.AffiliateID != affiliateID || c.Status == CommissionVoid {
			continue
		}
		t.SalesCount++
		t.SalesAmount += c.OrderAmount
		switch c.Status {
		case CommissionUnpaid:
			t.Unpaid += c.CommissionAmount
		case CommissionPaid:
			t.Paid += c.CommissionAmount
		}
	}
	return t, nil
}
func (m *memRepo) VoidCommission(_ context.Context, id, reason string, at time.Time) error {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.commissions[id]
	if !ok || c.Status != CommissionUnpaid { // WHERE status = 'unpaid' matches nothing
		return ErrCommissionChanged
	}
	c.Status, c.VoidReason, c.UpdatedAt = CommissionVoid, reason, at
	m.commissions[id] = c
	return nil
}
func (m *memRepo) CreatePayout(_ context.Context, p Payout, ids []string) (Payout, error) {
	m.hook()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[p.AffiliateID]; !ok {
		return Payout{}, ErrNotFound
	}
	var picked []string
	if len(ids) > 0 {
		for _, id := range ids {
			if c, ok := m.commissions[id]; ok && c.AffiliateID == p.AffiliateID && c.Status == CommissionUnpaid {
				picked = append(picked, id)
			}
		}
		if len(picked) != len(ids) {
			return Payout{}, ErrCommissionChanged
		}
	} else {
		for id, c := range m.commissions {
			if c.AffiliateID == p.AffiliateID && c.Status == CommissionUnpaid {
				picked = append(picked, id)
			}
		}
	}
	if len(picked) == 0 {
		return Payout{}, ErrNothingToPay
	}
	for _, id := range picked {
		c := m.commissions[id]
		p.Amount += c.CommissionAmount
		c.Status, c.PayoutID, c.UpdatedAt = CommissionPaid, p.ID, p.UpdatedAt
		m.commissions[id] = c
	}
	p.Count = len(picked)
	m.payouts[p.ID] = p
	return p, nil
}
func (m *memRepo) ListPayouts(_ context.Context, affiliateID string) ([]Payout, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Payout
	for _, p := range m.payouts {
		if p.AffiliateID == affiliateID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TransferredAt.After(out[j].TransferredAt) })
	return out, nil
}

func boolPtr(b bool) *bool { return &b }

func TestSaveSettings_NilEnabledKeepsCurrent(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 10, DefaultDiscountAmount: 10000, Enabled: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	got, err := r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 12, DefaultDiscountAmount: 5000})
	if err != nil || got.Enabled || got.DefaultCommissionPercent != 12 {
		t.Fatalf("got %+v err %v", got, err)
	}
	if st, _ := r.svc.Settings(ctx); st.Enabled {
		t.Fatalf("registration reopened: %+v", st)
	}
	// with nothing saved yet, an omitted enabled keeps the default (open)
	r2 := newRig(t)
	got, err = r2.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: 12, DefaultDiscountAmount: 5000})
	if err != nil || !got.Enabled {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestAdminUpdate_AfterSuspendKeepsVoucherInactive(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	out, _ := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	// the admin's read sees an active voucher; a suspend lands before the discount write
	r.repo.onWrite = func() {
		r.repo.onWrite = nil
		if err := r.svc.Suspend(ctx, "admin2", me.ID, "spam"); err != nil {
			t.Error(err)
		}
	}
	disc := int64(7000)
	if _, err := r.svc.AdminUpdate(ctx, "admin1", me.ID, AdminUpdateInput{DiscountAmount: &disc}); err != nil {
		t.Fatal(err)
	}
	v, _ := r.repo.GetVoucher(ctx, out.VoucherID)
	if v.IsActive || v.DiscountAmount != 7000 {
		t.Fatalf("voucher %+v", v)
	}
}

func TestCommissionPercent_CappedAt30(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	max := MaxCommissionPercent
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{CommissionPercent: &max}); err != nil {
		t.Fatalf("30%% refused: %v", err)
	}
	over := MaxCommissionPercent + 1
	if _, err := r.svc.AdminUpdate(ctx, "admin1", me.ID, AdminUpdateInput{CommissionPercent: &over}); err == nil {
		t.Fatal("31% accepted on update")
	}
	if _, err := r.svc.SaveSettings(ctx, "admin1", SettingsInput{DefaultCommissionPercent: over, DefaultDiscountAmount: 10000, Enabled: boolPtr(true)}); err == nil {
		t.Fatal("31% accepted as default")
	}
}
