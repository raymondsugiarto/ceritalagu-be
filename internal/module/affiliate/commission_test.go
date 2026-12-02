package affiliate

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yourorg/music-api/internal/module/pricing"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// active registers and approves rina and fills in her bank account (as she would on the
// dashboard); it returns the affiliate id and its voucher id.
func (r *rig) active(t *testing.T) (affID, voucherID string) {
	t.Helper()
	me := r.signUp(t, "rina", "RINA")
	out, err := r.svc.Approve(context.Background(), "admin1", me.ID, ApproveInput{})
	if err != nil {
		t.Fatal(err)
	}
	r.withBank(t, me.ID)
	return me.ID, out.VoucherID
}

// withBank fills in the bank account 1234567890 for affiliate id, as the affiliate does on the dashboard.
func (r *rig) withBank(t *testing.T, id string) {
	t.Helper()
	if _, err := r.svc.UpdateBank(context.Background(), r.mustGet(t, id),
		UpdateBankInput{BankName: "BCA", BankAccountNumber: "1234567890", BankAccountHolder: "Rina Sari"}); err != nil {
		t.Fatal(err)
	}
}

func TestPayout_NeedsBankAccount(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(context.Background(), "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	_, err := r.svc.Payout(context.Background(), "admin1", me.ID, PayoutInput{})
	wantErr(t, err, 409, "")
}

func (r *rig) mustGet(t *testing.T, id string) Affiliate {
	t.Helper()
	a, err := r.repo.GetByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (r *rig) earn(t *testing.T, order, voucher string, amount int64) {
	t.Helper()
	if err := r.svc.Earn(context.Background(), EarnInput{OrderID: order, VoucherID: voucher, Amount: amount, PaidAt: t0}); err != nil {
		t.Fatalf("earn %s: %v", order, err)
	}
}

func (r *rig) commissions(affID string) []Commission {
	cs, _ := r.repo.ListCommissions(context.Background(), affID, 0)
	return cs
}

func TestEarn_CreatesCommission(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 39000)
	cs := r.commissions(affID)
	if len(cs) != 1 {
		t.Fatalf("rows: %+v", cs)
	}
	c := cs[0]
	if c.CommissionAmount != 7800 || c.Status != CommissionUnpaid || c.CommissionPercent != 20 || c.OrderAmount != 39000 ||
		c.PaymentOrderID != "o1" || c.VoucherID != vid || c.AffiliateID != affID || c.ID == "" || !c.CreatedAt.Equal(t0) {
		t.Fatalf("commission: %+v", c)
	}
}

func TestEarn_FloorsAmount(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	pct := 15
	if _, err := r.svc.AdminUpdate(context.Background(), "admin1", affID, AdminUpdateInput{CommissionPercent: &pct}); err != nil {
		t.Fatal(err)
	}
	r.earn(t, "o1", vid, 39999)
	if cs := r.commissions(affID); len(cs) != 1 || cs[0].CommissionAmount != 5999 {
		t.Fatalf("rows: %+v", cs)
	}
}

func TestEarn_TwiceSameOrder(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 39000)
	r.earn(t, "o1", vid, 39000)
	if cs := r.commissions(affID); len(cs) != 1 {
		t.Fatalf("want 1 row, got %+v", cs)
	}
}

func TestEarn_ConcurrentSameOrder(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.svc.Earn(context.Background(), EarnInput{OrderID: "o1", VoucherID: vid, Amount: 39000, PaidAt: t0})
		}()
	}
	wg.Wait()
	if cs := r.commissions(affID); len(cs) != 1 {
		t.Fatalf("want 1 row, got %d", len(cs))
	}
}

func TestEarn_SnapshotsPercent(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 40000)
	pct := 30
	if _, err := r.svc.AdminUpdate(context.Background(), "admin1", affID, AdminUpdateInput{CommissionPercent: &pct}); err != nil {
		t.Fatal(err)
	}
	r.earn(t, "o2", vid, 40000)
	got := map[string]Commission{}
	for _, c := range r.commissions(affID) {
		got[c.PaymentOrderID] = c
	}
	if got["o1"].CommissionPercent != 20 || got["o1"].CommissionAmount != 8000 ||
		got["o2"].CommissionPercent != 30 || got["o2"].CommissionAmount != 12000 {
		t.Fatalf("rows: %+v", got)
	}
}

func TestEarn_SuspendedStillEarns(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	affID, vid := r.active(t)
	if err := r.svc.Suspend(ctx, "admin1", affID, "x"); err != nil {
		t.Fatal(err)
	}
	r.earn(t, "o1", vid, 39000)
	if cs := r.commissions(affID); len(cs) != 1 || cs[0].CommissionAmount != 7800 {
		t.Fatalf("rows: %+v", cs)
	}
}

func TestEarn_ManualVoucherIgnored(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.repo.vouchers["m1"] = pricing.Voucher{ID: "m1", Code: "HEMAT", Type: pricing.VoucherManual, IsActive: true}
	r.earn(t, "o1", "m1", 39000)
	if cs := r.commissions(affID); len(cs) != 0 {
		t.Fatalf("rows: %+v", cs)
	}
}

func TestEarn_UnknownVoucherOrNoAmountIsNoop(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", "nope", 39000)
	r.earn(t, "o2", vid, 0)
	r.earn(t, "", vid, 39000)
	if cs := r.commissions(affID); len(cs) != 0 {
		t.Fatalf("rows: %+v", cs)
	}
}

// seed inserts a commission straight into the fake store.
func (r *rig) seed(id, affID string, amount int64, st CommissionStatus) {
	r.repo.mu.Lock()
	defer r.repo.mu.Unlock()
	r.repo.commissions[id] = Commission{ID: id, AffiliateID: affID, PaymentOrderID: "ord-" + id, OrderAmount: amount * 10,
		CommissionPercent: 10, CommissionAmount: amount, Status: st, CreatedAt: t0, UpdatedAt: t0}
}

func TestPayout_MarksAllUnpaid(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionUnpaid)
	r.seed("c2", affID, 3900, CommissionUnpaid)
	r.seed("c3", affID, 5000, CommissionVoid)
	out, err := r.svc.Payout(ctx, "admin1", affID, PayoutInput{Reference: " TRF-1 ", TransferredAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	if out.Amount != 7800 || out.CommissionCount != 2 || out.Reference != "TRF-1" || out.BankName != "BCA" ||
		out.BankAccountMasked != "•••• 7890" || out.BankAccountHolder != "Rina Sari" || out.ID == "" {
		t.Fatalf("payout: %+v", out)
	}
	for _, id := range []string{"c1", "c2"} {
		c := r.repo.commissions[id]
		if c.Status != CommissionPaid || c.PayoutID != out.ID {
			t.Fatalf("%s: %+v", id, c)
		}
	}
	if c := r.repo.commissions["c3"]; c.Status != CommissionVoid || c.PayoutID != "" {
		t.Fatalf("void row touched: %+v", c)
	}
	e, ok := r.audit.last("affiliate.payout")
	if !ok {
		t.Fatal("no audit entry")
	}
	if strings.Contains(strings.ReplaceAll(toJSON(e.Diff), "•", ""), "1234567890") {
		t.Fatalf("unmasked account in audit: %v", e.Diff)
	}
	if e.Diff["amount"] != int64(7800) || e.Diff["bank_account"] != "•••• 7890" {
		t.Fatalf("diff: %v", e.Diff)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestPayout_SelectedIDs(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionUnpaid)
	r.seed("c2", affID, 1000, CommissionUnpaid)
	out, err := r.svc.Payout(ctx, "admin1", affID, PayoutInput{CommissionIDs: []string{"c2", "c2"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Amount != 1000 || r.repo.commissions["c1"].Status != CommissionUnpaid || r.repo.commissions["c2"].Status != CommissionPaid {
		t.Fatalf("out %+v c1 %+v c2 %+v", out, r.repo.commissions["c1"], r.repo.commissions["c2"])
	}
	if out.TransferredAt.IsZero() {
		t.Fatal("transferred_at not defaulted")
	}
}

func TestPayout_BadSelectionConflicts(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	affID, _ := r.active(t)
	other := r.signUp(t, "budi", "BUDI")
	r.seed("c1", affID, 3900, CommissionUnpaid)
	r.seed("c2", affID, 1000, CommissionPaid)
	r.seed("c3", other.ID, 700, CommissionUnpaid)
	for _, ids := range [][]string{{"c2"}, {"c3"}, {"c1", "zzz"}, {"c1", "c3"}} {
		_, err := r.svc.Payout(ctx, "admin1", affID, PayoutInput{CommissionIDs: ids})
		wantErr(t, err, 409, "")
	}
	if r.repo.commissions["c1"].Status != CommissionUnpaid || len(r.repo.payouts) != 0 {
		t.Fatal("a failed payout changed state")
	}
}

func TestPayout_NothingUnpaid(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.seed("c1", affID, 5000, CommissionVoid)
	_, err := r.svc.Payout(context.Background(), "admin1", affID, PayoutInput{})
	wantErr(t, err, 400, "")
}

func TestPayout_UnknownAffiliate(t *testing.T) {
	r := newRig(t)
	_, err := r.svc.Payout(context.Background(), "admin1", "nope", PayoutInput{})
	wantErr(t, err, 404, "")
}

func TestPayout_ReferenceTooLong(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.seed("c1", affID, 5000, CommissionUnpaid)
	_, err := r.svc.Payout(context.Background(), "admin1", affID, PayoutInput{Reference: strings.Repeat("x", 201)})
	wantErr(t, err, 400, "")
}

func TestVoid_Unpaid(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionUnpaid)
	if err := r.svc.VoidCommission(context.Background(), "admin1", "c1", " fraud "); err != nil {
		t.Fatal(err)
	}
	c := r.repo.commissions["c1"]
	if c.Status != CommissionVoid || c.VoidReason != "fraud" {
		t.Fatalf("row: %+v", c)
	}
	if _, ok := r.audit.last("affiliate.commission_void"); !ok {
		t.Fatal("no audit entry")
	}
	// A voided commission is not resurrected by a later Earn for the same order.
	r.earn(t, "ord-c1", r.repo.rows[affID].VoucherID, 39000)
	if n := len(r.commissions(affID)); n != 1 {
		t.Fatalf("void row re-earned: %d rows", n)
	}
}

func TestVoid_PaidRejected(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionPaid)
	r.seed("c2", affID, 3900, CommissionVoid)
	for _, id := range []string{"c1", "c2"} {
		wantErr(t, r.svc.VoidCommission(context.Background(), "admin1", id, "x"), 409, "")
	}
	if r.repo.commissions["c1"].Status != CommissionPaid {
		t.Fatal("paid row changed")
	}
}

func TestVoid_NotFoundAndNoReason(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionUnpaid)
	wantErr(t, r.svc.VoidCommission(context.Background(), "admin1", "zzz", "x"), 404, "")
	wantErr(t, r.svc.VoidCommission(context.Background(), "admin1", "c1", "  "), 400, "")
}

func TestMe_Dashboard(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	affID, _ := r.active(t)
	r.seed("c1", affID, 3900, CommissionUnpaid)
	r.seed("c2", affID, 1000, CommissionPaid)
	r.seed("c3", affID, 500, CommissionVoid)
	if _, err := r.svc.Payout(ctx, "admin1", affID, PayoutInput{Reference: "R1", TransferredAt: t0}); err != nil {
		t.Fatal(err)
	}
	r.seed("c4", affID, 2000, CommissionUnpaid)
	out, err := r.svc.Me(ctx, r.mustGet(t, affID))
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusActive || out.Code != "RINA" || out.Link != "https://ceritalagu.test/?kode=RINA" ||
		out.DiscountAmount != 15000 || out.CommissionPercent == nil || *out.CommissionPercent != 20 {
		t.Fatalf("out: %+v", out)
	}
	// c1 was paid by the payout above; c4 is the only unpaid; void is excluded from sales.
	if out.Totals == nil || out.Totals.Unpaid != 2000 || out.Totals.Paid != 3900+1000 || out.Totals.SalesAmount != (3900+1000+2000)*10 ||
		out.Totals.SalesCount != 3 {
		t.Fatalf("totals: %+v", out.Totals)
	}
	if len(out.Commissions) != 4 || len(out.Payouts) != 1 || out.Payouts[0].Reference != "R1" || out.Payouts[0].Amount != 3900 {
		t.Fatalf("lists: %+v", out)
	}
}

func TestMe_LimitsTo50(t *testing.T) {
	r := newRig(t)
	affID, _ := r.active(t)
	for i := 0; i < 60; i++ {
		r.seed("c"+string(rune('A'+i/26))+string(rune('a'+i%26)), affID, 100, CommissionUnpaid)
	}
	out, err := r.svc.Me(context.Background(), r.mustGet(t, affID))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Commissions) != 50 || out.Totals.Unpaid != 6000 {
		t.Fatalf("len %d totals %+v", len(out.Commissions), out.Totals)
	}
}

func TestMe_HidesBuyer(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 39000)
	_ = affID
	out, err := r.svc.Me(context.Background(), r.mustGet(t, affID))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out.Commissions)
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("%s %v", raw, err)
	}
	for k := range rows[0] {
		switch k {
		case "date", "amount_paid", "commission", "status":
		default:
			t.Fatalf("unexpected key %q in %s", k, raw)
		}
	}
	for _, bad := range []string{"email", "name", "song", "order", "user", "buyer"} {
		if strings.Contains(strings.ToLower(string(raw)), bad) {
			t.Fatalf("%q leaked: %s", bad, raw)
		}
	}
	if rows[0]["amount_paid"] != float64(39000) || rows[0]["commission"] != float64(7800) || rows[0]["status"] != "unpaid" {
		t.Fatalf("row: %v", rows[0])
	}
}
