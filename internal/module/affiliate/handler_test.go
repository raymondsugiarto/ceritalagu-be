package affiliate

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yourorg/music-api/config"
	"github.com/yourorg/music-api/internal/app"
	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/auth"
	"github.com/yourorg/music-api/internal/module/user"
)

// fakeAuth signs in the token "tok-<userID>" as that user.
type fakeAuth struct{ users map[string]user.User }

func (f fakeAuth) Authenticate(_ context.Context, token string) (user.User, error) {
	if u, ok := f.users[strings.TrimPrefix(token, "tok-")]; ok && strings.HasPrefix(token, "tok-") {
		return u, nil
	}
	return user.User{}, apperror.Unauthorized("Silakan masuk terlebih dahulu.").WithReason(apperror.ReasonLoginRequired)
}

type httpRig struct {
	*rig
	srv *app.App
}

// adminGuard lets requests with header X-Admin through and sets nothing else.
func adminGuard(c fiber.Ctx) error {
	if c.Get("X-Admin") == "" {
		return apperror.Unauthorized("Silakan masuk sebagai admin.")
	}
	return c.Next()
}

func newHTTPRig(t *testing.T) *httpRig {
	t.Helper()
	t.Setenv("CONFIG_DIR", "example")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	au := fakeAuth{users: map[string]user.User{"u-rina": r.rina, "u-budi": userBudi}}
	h := NewHandler(r.svc, au, adminGuard, func(fiber.Ctx) string { return "admin1" })
	srv := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), app.NewHealth(), h)
	return &httpRig{rig: r, srv: srv}
}

func (h *httpRig) call(t *testing.T, method, path, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := h.srv.Fiber().Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var env map[string]any
	_ = json.Unmarshal(raw, &env)
	return resp.StatusCode, env
}

func rina() map[string]string   { return map[string]string{"Cookie": auth.CookieName + "=tok-u-rina"} }
func admin1() map[string]string { return map[string]string{"X-Admin": "1"} }

func TestHandler_MeRequiresLogin(t *testing.T) {
	h := newHTTPRig(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/affiliate/me"}, {http.MethodPost, "/affiliate"}, {http.MethodPut, "/affiliate/me/bank"},
	} {
		code, env := h.call(t, c.method, c.path, `{}`, nil)
		if code != http.StatusUnauthorized || env["reason"] != "login_required" {
			t.Fatalf("%s %s: %d %v", c.method, c.path, code, env)
		}
	}
}

func TestHandler_MeNotRegistered404(t *testing.T) {
	h := newHTTPRig(t)
	if code, env := h.call(t, http.MethodGet, "/affiliate/me", "", rina()); code != http.StatusNotFound {
		t.Fatalf("%d %v", code, env)
	}
}

func TestHandler_ProgramIsPublic(t *testing.T) {
	h := newHTTPRig(t)
	code, env := h.call(t, http.MethodGet, "/affiliate/program", "", nil)
	d, _ := env["data"].(map[string]any)
	if code != http.StatusOK || d["enabled"] != true || d["default_discount_amount"] != float64(10000) ||
		d["default_commission_percent"] != float64(10) {
		t.Fatalf("%d %v", code, env)
	}
}

func TestHandler_AdminRoutesGuarded(t *testing.T) {
	h := newHTTPRig(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/admin/affiliate-settings"}, {http.MethodPut, "/admin/affiliate-settings"},
		{http.MethodGet, "/admin/affiliates"}, {http.MethodGet, "/admin/affiliates/x"},
		{http.MethodPost, "/admin/affiliates/x/approve"}, {http.MethodPost, "/admin/affiliates/x/reject"},
		{http.MethodPost, "/admin/affiliates/x/suspend"}, {http.MethodPost, "/admin/affiliates/x/payouts"},
		{http.MethodPost, "/admin/affiliates/x/reveal-account"}, {http.MethodPatch, "/admin/affiliates/x"},
		{http.MethodPost, "/admin/affiliate-commissions/x/void"},
	} {
		if code, env := h.call(t, c.method, c.path, `{}`, rina()); code != http.StatusUnauthorized {
			t.Fatalf("%s %s: %d %v", c.method, c.path, code, env)
		}
	}
}

func TestHandler_Flow(t *testing.T) {
	h := newHTTPRig(t)
	code, env := h.call(t, http.MethodPost, "/affiliate", `{"code":"rina","bank_name":"BCA","bank_account_number":"1234567890","bank_account_holder":"Rina Sari"}`, rina())
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("register: %d %v", code, env)
	}
	id := env["data"].(map[string]any)["id"].(string)

	code, env = h.call(t, http.MethodGet, "/admin/affiliates?status=pending", "", admin1())
	list := env["data"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("list: %d %v", code, env)
	}
	if _, ok := list[0].(map[string]any)["totals"]; !ok {
		t.Fatalf("list row has no totals: %v", list[0])
	}

	if code, env = h.call(t, http.MethodPost, "/admin/affiliates/"+id+"/approve", `{}`, admin1()); code != 200 {
		t.Fatalf("approve: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodGet, "/affiliate/me", "", rina())
	if d := env["data"].(map[string]any); code != 200 || d["status"] != "active" || d["bank_account_masked"] != "•••• 7890" {
		t.Fatalf("me: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPost, "/admin/affiliates/"+id+"/reveal-account", ``, admin1())
	if d := env["data"].(map[string]any); code != 200 || d["bank_account_number"] != "1234567890" {
		t.Fatalf("reveal: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPut, "/admin/affiliate-settings", `{"default_commission_percent":12,"default_discount_amount":5000,"enabled":true}`, admin1())
	if code != 200 {
		t.Fatalf("settings: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPut, "/admin/affiliate-settings", `{"default_commission_percent":12,"default_discount_amount":5000,"enabled":false}`, admin1())
	if d, _ := env["data"].(map[string]any); code != 200 || d["enabled"] != false {
		t.Fatalf("settings close: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPut, "/admin/affiliate-settings", `{"default_commission_percent":15,"default_discount_amount":5000}`, admin1())
	if d, _ := env["data"].(map[string]any); code != 200 || d["enabled"] != false || d["default_commission_percent"] != float64(15) {
		t.Fatalf("settings without enabled must keep it: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPatch, "/admin/affiliates/"+id, `{"commission_percent":20}`, admin1())
	if code != 200 {
		t.Fatalf("patch: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPost, "/admin/affiliates/"+id+"/suspend", `{"note":"spam"}`, admin1())
	if code != 200 {
		t.Fatalf("suspend: %d %v", code, env)
	}
}

func TestHandler_BadID(t *testing.T) {
	h := newHTTPRig(t)
	if code, _ := h.call(t, http.MethodGet, "/admin/affiliates/not-a-uuid", "", admin1()); code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", code)
	}
}

// fakeRefs maps order IDs to invoice numbers.
type fakeRefs map[string]string

func (f fakeRefs) InvoiceNumbers(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if v, ok := f[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func TestAdminList_Totals(t *testing.T) {
	r := newRig(t)
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 39000)
	r.earn(t, "o2", vid, 20000)
	out, err := r.svc.AdminList(context.Background(), "")
	if err != nil || len(out) != 1 || out[0].ID != affID {
		t.Fatalf("%v %+v", err, out)
	}
	if tt := out[0].Totals; tt == nil || tt.SalesCount != 2 || tt.Unpaid != 5900 || tt.Paid != 0 {
		t.Fatalf("totals: %+v", out[0].Totals)
	}
}

func TestAdminGet_CommissionsAndPayouts(t *testing.T) {
	r := newRig(t)
	r.svc.WithOrderRefs(fakeRefs{"o1": "INV-1"})
	affID, vid := r.active(t)
	r.earn(t, "o1", vid, 39000)
	r.earn(t, "o2", vid, 20000)

	d, err := r.svc.AdminGet(context.Background(), affID)
	if err != nil {
		t.Fatal(err)
	}
	if d.LastPayoutAt != nil || len(d.Payouts) != 0 || len(d.Commissions) != 2 {
		t.Fatalf("before payout: %+v", d)
	}
	var withInv int
	for _, c := range d.Commissions {
		if c.ID == "" || c.Commission == 0 || c.Percent != 10 || c.Status != CommissionUnpaid || c.AmountPaid == 0 {
			t.Fatalf("commission: %+v", c)
		}
		if c.InvoiceNumber == "INV-1" {
			withInv++
		}
	}
	if withInv != 1 {
		t.Fatalf("invoice refs: %+v", d.Commissions)
	}
	if d.Totals == nil || d.Totals.SalesCount != 2 {
		t.Fatalf("totals: %+v", d.Totals)
	}

	if _, err := r.svc.Payout(context.Background(), "admin1", affID, PayoutInput{TransferredAt: t0, Reference: "TRX1"}); err != nil {
		t.Fatal(err)
	}
	d, _ = r.svc.AdminGet(context.Background(), affID)
	if d.LastPayoutAt == nil || !d.LastPayoutAt.Equal(t0) || len(d.Payouts) != 1 || d.Payouts[0].Reference != "TRX1" ||
		d.Payouts[0].Amount != 5900 || d.Payouts[0].BankAccountMasked == "" {
		t.Fatalf("after payout: %+v", d)
	}
}
