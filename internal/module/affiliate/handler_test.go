package affiliate

import (
	"context"
	"encoding/json"
	"fmt"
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
)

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
	h := NewHandler(r.svc, adminGuard, func(fiber.Ctx) string { return "admin1" }, false)
	srv := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), app.NewHealth(), h)
	return &httpRig{rig: r, srv: srv}
}

func (h *httpRig) call(t *testing.T, method, path, body string, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	resp, env := h.do(t, method, path, body, hdr)
	return resp.StatusCode, env
}

// do is call that also returns the response (headers, cookies).
func (h *httpRig) do(t *testing.T, method, path, body string, hdr map[string]string) (*http.Response, map[string]any) {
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
	return resp, env
}

// signedIn signs rina up through the API, approves her and signs her in; it returns her id and the
// affiliate_session cookie.
func (h *httpRig) signedIn(t *testing.T) (string, *http.Cookie) {
	t.Helper()
	code, env := h.call(t, http.MethodPost, "/affiliate/sign-up", signUpJSON("rina", "rina"), nil)
	if code != http.StatusCreated {
		t.Fatalf("sign up: %d %v", code, env)
	}
	if d, _ := env["data"].(map[string]any); d["status"] != "pending" {
		t.Fatalf("sign up data: %v", env)
	}
	a, _ := h.repo.byUsername("rina")
	if code, env := h.call(t, http.MethodPost, "/admin/affiliates/"+a.ID+"/approve", `{}`, admin1()); code != 200 {
		t.Fatalf("approve: %d %v", code, env)
	}
	resp, env := h.do(t, http.MethodPost, "/affiliate/sign-in", `{"username":"Rina","password":"`+testPassword+`"}`, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("sign in: %d %v", resp.StatusCode, env)
	}
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookieName {
			if code, env := h.call(t, http.MethodPut, "/affiliate/me/bank",
				`{"bank_name":"BCA","bank_account_number":"1234567890","bank_account_holder":"Rina Sari"}`, cookieHdr(c)); code != 200 {
				t.Fatalf("bank: %d %v", code, env)
			}
			return a.ID, c
		}
	}
	t.Fatalf("no %s cookie: %v", SessionCookieName, resp.Header.Values("Set-Cookie"))
	return "", nil
}

func signUpJSON(username, code string) string {
	b, _ := json.Marshal(map[string]string{"name": "Rina", "email": username + "@example.com", "phone": "081234567",
		"username": username, "password": testPassword, "password_confirm": testPassword, "code": code,
		"promo_channel": "@" + username})
	return string(b)
}

func cookieHdr(c *http.Cookie) map[string]string {
	return map[string]string{"Cookie": c.Name + "=" + c.Value}
}

// customer is a customer session cookie: it must not open any affiliate route.
func customer() map[string]string {
	return map[string]string{"Cookie": auth.CookieName + "=tok-u-rina"}
}
func admin1() map[string]string { return map[string]string{"X-Admin": "1"} }

func TestHandler_MeRequiresAffiliateSession(t *testing.T) {
	h := newHTTPRig(t)
	for _, hdr := range []map[string]string{nil, customer(), {"Cookie": SessionCookieName + "=garbage"}} {
		for _, c := range []struct{ method, path string }{
			{http.MethodGet, "/affiliate/me"}, {http.MethodPut, "/affiliate/me/bank"},
		} {
			code, env := h.call(t, c.method, c.path, `{}`, hdr)
			if code != http.StatusUnauthorized || env["reason"] != "login_required" {
				t.Fatalf("%s %s %v: %d %v", c.method, c.path, hdr, code, env)
			}
		}
	}
	// the old "register while signed in as a customer" route is gone
	if code, env := h.call(t, http.MethodPost, "/affiliate", `{}`, customer()); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /affiliate: %d %v", code, env)
	}
}

func TestHandler_SignInSetsCookie(t *testing.T) {
	h := newHTTPRig(t)
	_, c := h.signedIn(t)
	if c.Path != "/api/v1/affiliate" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Value == "" || c.MaxAge <= 0 {
		t.Fatalf("cookie: %+v", c)
	}
	code, env := h.call(t, http.MethodGet, "/affiliate/me", "", cookieHdr(c))
	d, _ := env["data"].(map[string]any)
	if code != 200 || d["status"] != "active" || d["username"] != "rina" || d["bank_account_masked"] != "•••• 7890" {
		t.Fatalf("me: %d %v", code, env)
	}
	if _, ok := d["email"]; ok {
		t.Fatalf("email in the affiliate's own view: %v", d)
	}
	code, env = h.call(t, http.MethodPut, "/affiliate/me/bank",
		`{"bank_name":"BNI","bank_account_number":"5550001111","bank_account_holder":"Rina"}`, cookieHdr(c))
	if d, _ := env["data"].(map[string]any); code != 200 || d["bank_account_masked"] != "•••• 1111" {
		t.Fatalf("bank: %d %v", code, env)
	}
	resp, _ := h.do(t, http.MethodPost, "/affiliate/sign-out", "", cookieHdr(c))
	cleared := false
	for _, k := range resp.Cookies() {
		if k.Name == SessionCookieName && k.Value == "" && k.Path == "/api/v1/affiliate" {
			cleared = true
		}
	}
	if resp.StatusCode != 200 || !cleared {
		t.Fatalf("sign out: %d %v", resp.StatusCode, resp.Header.Values("Set-Cookie"))
	}
}

func TestHandler_SignInErrors(t *testing.T) {
	h := newHTTPRig(t)
	if code, env := h.call(t, http.MethodPost, "/affiliate/sign-up", signUpJSON("rina", "rina"), nil); code != http.StatusCreated {
		t.Fatalf("sign up: %d %v", code, env)
	}
	resp, env := h.do(t, http.MethodPost, "/affiliate/sign-in", `{"username":"rina","password":"`+testPassword+`"}`, nil)
	if resp.StatusCode != http.StatusForbidden || env["reason"] != "affiliate_pending" || len(resp.Cookies()) != 0 {
		t.Fatalf("pending: %d %v", resp.StatusCode, env)
	}
	code, env := h.call(t, http.MethodPost, "/affiliate/sign-in", `{"username":"rina","password":"salah-sekali"}`, nil)
	if code != http.StatusUnauthorized || env["reason"] != "invalid_credentials" {
		t.Fatalf("wrong password: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodPost, "/affiliate/sign-up", signUpJSON("rina", "rina2"), nil)
	if code != http.StatusConflict || env["reason"] != "affiliate_username_taken" {
		t.Fatalf("username taken: %d %v", code, env)
	}
}

func TestHandler_AdminSetPassword(t *testing.T) {
	h := newHTTPRig(t)
	id, c := h.signedIn(t)
	code, env := h.call(t, http.MethodPost, "/admin/affiliates/"+id+"/password", `{"password":"baru-rahasia-1"}`, admin1())
	if code != 200 {
		t.Fatalf("set password: %d %v", code, env)
	}
	if code, env := h.call(t, http.MethodGet, "/affiliate/me", "", cookieHdr(c)); code != http.StatusUnauthorized {
		t.Fatalf("old session still works: %d %v", code, env)
	}
	code, env = h.call(t, http.MethodGet, "/admin/affiliates/"+id, "", admin1())
	if d, _ := env["data"].(map[string]any); code != 200 || d["username"] != "rina" || d["email"] != "rina@example.com" ||
		d["phone"] != "081234567" || d["name"] != "Rina" {
		t.Fatalf("detail: %d %v", code, env)
	}
	if strings.Contains(fmt.Sprint(env), "$2") {
		t.Fatalf("hash leaked: %v", env)
	}
}

func TestHandler_ProgramIsPublic(t *testing.T) {
	h := newHTTPRig(t)
	code, env := h.call(t, http.MethodGet, "/affiliate/program", "", nil)
	d, _ := env["data"].(map[string]any)
	if code != http.StatusOK || d["enabled"] != true || d["default_discount_amount"] != float64(15000) ||
		d["default_commission_percent"] != float64(20) {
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
		{http.MethodPost, "/admin/affiliates/x/password"},
		{http.MethodPost, "/admin/affiliate-commissions/x/void"},
	} {
		if code, env := h.call(t, c.method, c.path, `{}`, customer()); code != http.StatusUnauthorized {
			t.Fatalf("%s %s: %d %v", c.method, c.path, code, env)
		}
	}
}

func TestHandler_Flow(t *testing.T) {
	h := newHTTPRig(t)
	code, env := h.call(t, http.MethodPost, "/affiliate/sign-up", signUpJSON("rina", "rina"), nil)
	if code != http.StatusCreated {
		t.Fatalf("sign up: %d %v", code, env)
	}
	a, _ := h.repo.byUsername("rina")
	id := a.ID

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
	// No bank account yet (sign-up does not ask for one): a payout is refused until she adds it.
	if code, env = h.call(t, http.MethodPost, "/admin/affiliates/"+id+"/payouts", `{}`, admin1()); code != http.StatusConflict {
		t.Fatalf("payout without bank: %d %v", code, env)
	}
	resp, _ := h.do(t, http.MethodPost, "/affiliate/sign-in", `{"username":"rina","password":"`+testPassword+`"}`, nil)
	var sess *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookieName {
			sess = c
		}
	}
	if sess == nil {
		t.Fatal("no session")
	}
	if code, env = h.call(t, http.MethodPut, "/affiliate/me/bank",
		`{"bank_name":"BCA","bank_account_number":"1234567890","bank_account_holder":"Rina Sari"}`, cookieHdr(sess)); code != 200 {
		t.Fatalf("bank: %d %v", code, env)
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
	if tt := out[0].Totals; tt == nil || tt.SalesCount != 2 || tt.Unpaid != 11800 || tt.Paid != 0 {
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
		if c.ID == "" || c.Commission == 0 || c.Percent != 20 || c.Status != CommissionUnpaid || c.AmountPaid == 0 {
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
		d.Payouts[0].Amount != 11800 || d.Payouts[0].BankAccountMasked == "" {
		t.Fatalf("after payout: %+v", d)
	}
}
