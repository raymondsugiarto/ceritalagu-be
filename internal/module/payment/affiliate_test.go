package payment

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/affiliate"
	"github.com/yourorg/music-api/internal/module/notification"
	"github.com/yourorg/music-api/internal/module/payment/doku"
	"github.com/yourorg/music-api/internal/module/user"
)

// The real affiliate service is what serve.go wires in.
var _ Affiliates = (*affiliate.Service)(nil)

// The payment repository answers the affiliate admin detail's invoice lookup.
var _ affiliate.OrderRefs = (*GormRepository)(nil)

// fakeAffiliates stands in for affiliate.Service: owners by affiliate ID, and an Earn that records every
// call and, like the real one, stores at most one commission per order.
type fakeAffiliates struct {
	mu          sync.Mutex
	owners      map[string]user.User
	calls       []affiliate.EarnInput
	commissions map[string]affiliate.EarnInput // by order ID
	earnErr     error
}

func newFakeAffiliates(owner user.User) *fakeAffiliates {
	return &fakeAffiliates{owners: map[string]user.User{"a1": owner}, commissions: map[string]affiliate.EarnInput{}}
}

func (f *fakeAffiliates) OwnerOf(_ context.Context, id string) (user.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.owners[id]
	if !ok {
		return user.User{}, apperror.NotFound("Afiliasi tidak ditemukan.")
	}
	return u, nil
}

func (f *fakeAffiliates) Earn(_ context.Context, in affiliate.EarnInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	if f.earnErr != nil {
		return f.earnErr
	}
	if _, ok := f.commissions[in.OrderID]; !ok {
		f.commissions[in.OrderID] = in
	}
	return nil
}

// rina is the affiliate behind voucher RINA: someone other than the buyer u1 (a@b.c).
var rina = user.User{ID: "u9", Email: "rina@x.y", Phone: "+62 811-0000-1111"}

func withAffiliates(f fixture, a *fakeAffiliates) fixture {
	f.svc.WithAffiliates(a)
	return f
}

// pay settles the order through the customer's status check.
func pay(t *testing.T, f fixture, orderID string) {
	t.Helper()
	o := f.repo.m[orderID]
	if _, err := f.svc.apply(context.Background(), o, doku.StatusResult{Status: doku.StatusSuccess, Channel: "QRIS"}, false); err != nil {
		t.Fatal(err)
	}
}

func wantReason(t *testing.T, err error, status int, reason string) {
	t.Helper()
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != status || ae.Reason != reason {
		t.Fatalf("err = %v, want %d %s", err, status, reason)
	}
}

func TestCheckout_AffiliateReusableSameBuyer(t *testing.T) {
	f := withAffiliates(newFixture(t), newFakeAffiliates(rina))
	ctx := context.Background()
	addSong(t, f, "s2", "u1")
	a, err := f.svc.Checkout(ctx, f.v, "s1", "RINA")
	if err != nil {
		t.Fatal(err)
	}
	pay(t, f, a.OrderID)
	if _, err := f.svc.Quote(ctx, f.v, "s2", "rina"); err != nil {
		t.Fatalf("quote: %v", err)
	}
	b, err := f.svc.Checkout(ctx, f.v, "s2", "RINA")
	if err != nil {
		t.Fatalf("second use of an affiliate code: %v", err)
	}
	if b.Amount != 44000 {
		t.Fatalf("amount = %d, want 44000", b.Amount)
	}
}

func TestCheckout_AffiliateReusableWithoutAffiliatesWired(t *testing.T) {
	f := newFixture(t) // no WithAffiliates: no self-use check and no Earn, reuse still allowed
	ctx := context.Background()
	addSong(t, f, "s2", "u1")
	a, err := f.svc.Checkout(ctx, f.v, "s1", "RINA")
	if err != nil {
		t.Fatal(err)
	}
	pay(t, f, a.OrderID)
	if _, err := f.svc.Checkout(ctx, f.v, "s2", "RINA"); err != nil {
		t.Fatal(err)
	}
}

func TestCheckout_ManualStillOncePerBuyer(t *testing.T) {
	f := withAffiliates(newFixture(t), newFakeAffiliates(rina))
	ctx := context.Background()
	addSong(t, f, "s2", "u1")
	a, err := f.svc.Checkout(ctx, f.v, "s1", "HEMAT10")
	if err != nil {
		t.Fatal(err)
	}
	pay(t, f, a.OrderID)
	_, err = f.svc.Quote(ctx, f.v, "s2", "HEMAT10")
	wantReason(t, err, http.StatusConflict, apperror.ReasonVoucherAlreadyUsed)
	_, err = f.svc.Checkout(ctx, f.v, "s2", "HEMAT10")
	wantReason(t, err, http.StatusConflict, apperror.ReasonVoucherAlreadyUsed)
}

func TestCheckout_AffiliateUnlimitedQuota(t *testing.T) {
	f := withAffiliates(newFixture(t), newFakeAffiliates(rina))
	now := time.Now().UTC()
	for i, uid := range []string{"p1", "p2", "p3", "p4", "p5"} {
		id := "paid-" + uid
		f.repo.m[id] = Order{ID: id, InvoiceNumber: "INV-" + uid, UserID: uid, SongID: "x" + string(rune('0'+i)),
			VoucherID: "v3", VoucherCode: "RINA", Amount: 44000, Status: StatusPaid, PaidAt: &now}
	}
	if _, err := f.svc.Checkout(context.Background(), f.v, "s1", "RINA"); err != nil {
		t.Fatalf("unlimited affiliate code refused: %v", err)
	}
}

func TestQuote_SelfUseByUserID(t *testing.T) {
	f := withAffiliates(newFixture(t), newFakeAffiliates(user.User{ID: "u1", Email: "a@b.c"}))
	ctx := context.Background()
	_, err := f.svc.Quote(ctx, f.v, "s1", "RINA")
	wantReason(t, err, http.StatusBadRequest, apperror.ReasonAffiliateSelfUse)
	_, err = f.svc.Checkout(ctx, f.v, "s1", "RINA")
	wantReason(t, err, http.StatusBadRequest, apperror.ReasonAffiliateSelfUse)
	var ae *apperror.Error
	if errors.As(err, &ae) && ae.Message != "Kode ini milikmu sendiri, tidak bisa dipakai." {
		t.Fatalf("message = %q", ae.Message)
	}
	if f.gw.created != 0 || len(f.repo.m) != 0 {
		t.Fatal("an order was opened for a self-used code")
	}
}

func TestQuote_SelfUseByEmail(t *testing.T) {
	// Another account, same email in other case and padding.
	f := withAffiliates(newFixture(t), newFakeAffiliates(user.User{ID: "u9", Email: "  A@B.C "}))
	ctx := context.Background()
	_, err := f.svc.Quote(ctx, f.v, "s1", "RINA")
	wantReason(t, err, http.StatusBadRequest, apperror.ReasonAffiliateSelfUse)
	_, err = f.svc.Checkout(ctx, f.v, "s1", "RINA")
	wantReason(t, err, http.StatusBadRequest, apperror.ReasonAffiliateSelfUse)
}

func TestQuote_SelfUseByPhone(t *testing.T) {
	f := withAffiliates(newFixture(t), newFakeAffiliates(rina))
	ctx := context.Background()
	buyer, _ := f.users.GetByID(ctx, "u1")
	for _, phone := range []string{"081100001111", "6281100001111", "+62 811 0000 1111"} {
		buyer.Phone = phone
		if err := f.users.Update(ctx, buyer); err != nil {
			t.Fatal(err)
		}
		_, err := f.svc.Quote(ctx, f.v, "s1", "RINA")
		wantReason(t, err, http.StatusBadRequest, apperror.ReasonAffiliateSelfUse)
	}
	buyer.Phone = "081299998888"
	if err := f.users.Update(ctx, buyer); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Quote(ctx, f.v, "s1", "RINA"); err != nil {
		t.Fatalf("different phone blocked: %v", err)
	}
}

func TestQuote_EmptyContactsNeverMatch(t *testing.T) {
	ctx := context.Background()
	f := withAffiliates(newFixture(t), newFakeAffiliates(user.User{ID: "u9"}))
	buyer, _ := f.users.GetByID(ctx, "u1")
	buyer.Email, buyer.Phone = "", ""
	if err := f.users.Update(ctx, buyer); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Quote(ctx, f.v, "s1", "RINA"); err != nil {
		t.Fatalf("empty contacts matched: %v", err)
	}
}

func TestQuote_ManualVoucherSkipsOwnerLookup(t *testing.T) {
	a := &fakeAffiliates{owners: map[string]user.User{}, commissions: map[string]affiliate.EarnInput{}}
	f := withAffiliates(newFixture(t), a)
	if _, err := f.svc.Quote(context.Background(), f.v, "s1", "HEMAT10"); err != nil {
		t.Fatal(err)
	}
}

func TestApply_CommissionOnce(t *testing.T) {
	a := newFakeAffiliates(rina)
	f := withAffiliates(newFixture(t), a)
	ctx := context.Background()
	co, err := f.svc.Checkout(ctx, f.v, "s1", "RINA")
	if err != nil {
		t.Fatal(err)
	}
	// The customer's status check, then DOKU's notification for the same order.
	pay(t, f, co.OrderID)
	o := f.repo.m[co.OrderID]
	h := http.Header{}
	h.Set("Signature", "ok")
	body := []byte(`{"order":{"invoice_number":"` + o.InvoiceNumber + `","amount":44000},"transaction":{"status":"SUCCESS"}}`)
	if err := f.svc.HandleNotification(ctx, h, body); err != nil {
		t.Fatal(err)
	}
	if len(a.calls) != 2 {
		t.Fatalf("Earn called %d times, want 2 (every SUCCESS)", len(a.calls))
	}
	for _, c := range a.calls {
		if c.OrderID != co.OrderID || c.VoucherID != "v3" || c.Amount != 44000 || c.PaidAt.IsZero() {
			t.Fatalf("earn input = %+v", c)
		}
	}
	if len(a.commissions) != 1 {
		t.Fatalf("%d commissions, want 1", len(a.commissions))
	}
}

func TestApply_NoVoucherNoEarn(t *testing.T) {
	a := newFakeAffiliates(rina)
	f := withAffiliates(newFixture(t), a)
	co, err := f.svc.Checkout(context.Background(), f.v, "s1", "")
	if err != nil {
		t.Fatal(err)
	}
	pay(t, f, co.OrderID)
	if len(a.calls) != 0 {
		t.Fatalf("Earn called for an order without voucher: %+v", a.calls)
	}
}

// earnFails opens a RINA order whose commission will fail, with receipts captured.
func earnFails(t *testing.T) (fixture, *fakeAffiliates, fakeReceipts, Order) {
	t.Helper()
	a := newFakeAffiliates(rina)
	f := withAffiliates(newFixture(t), a)
	rc := fakeReceipts{sent: make(chan notification.PaidOrder, 4)}
	f.svc.WithReceipts(rc)
	co, err := f.svc.Checkout(context.Background(), f.v, "s1", "RINA")
	if err != nil {
		t.Fatal(err)
	}
	a.earnErr = errors.New("db down")
	return f, a, rc, f.repo.m[co.OrderID]
}

func wantReceipt(t *testing.T, rc fakeReceipts, orderID string) {
	t.Helper()
	select {
	case p := <-rc.sent:
		if p.OrderID != orderID {
			t.Fatalf("receipt for %s, want %s", p.OrderID, orderID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receipt not sent although this call marked the order paid")
	}
}

func TestApply_EarnErrorFromNotificationIsInternal(t *testing.T) {
	f, a, rc, o := earnFails(t)
	_, err := f.svc.apply(context.Background(), o, doku.StatusResult{Status: doku.StatusSuccess, Channel: "QRIS"}, true)
	wantReason(t, err, http.StatusInternalServerError, "") // DOKU retries the notification
	if len(a.calls) != 1 {
		t.Fatalf("Earn called %d times", len(a.calls))
	}
	// The order is still paid, the song unlocked and the receipt sent: only the commission is retried.
	if f.repo.m[o.ID].Status != StatusPaid || !f.songs["s1"].IsUnlocked {
		t.Fatal("order not settled before Earn")
	}
	wantReceipt(t, rc, o.ID)
}

func TestApply_EarnErrorOnStatusCheckIsLogged(t *testing.T) {
	f, a, rc, o := earnFails(t)
	got, err := f.svc.apply(context.Background(), o, doku.StatusResult{Status: doku.StatusSuccess, Channel: "QRIS"}, false)
	if err != nil {
		t.Fatalf("status check failed on a commission error: %v", err)
	}
	if got.Status != StatusPaid || len(a.calls) != 1 {
		t.Fatalf("order = %s, Earn calls = %d", got.Status, len(a.calls))
	}
	wantReceipt(t, rc, o.ID)
}
