package affiliate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

func init() { bcryptCost = bcrypt.MinCost } // keep the suite fast

const testPassword = "rahasia123"

// signUpInput is a valid sign-up for username with the requested code.
func signUpInput(username, code string) SignUpInput {
	name := strings.ToUpper(username[:1]) + username[1:]
	return SignUpInput{Name: name, Email: username + "@example.com", Phone: "08123456" + fmt.Sprint(len(username)),
		Username: username, Password: testPassword, PasswordConfirm: testPassword, Code: code, PromoChannel: "@" + username,
		BankName: "BCA", BankAccountNumber: "1234567890", BankAccountHolder: name + " Sari"}
}

// signUp signs username up (pending) and returns the stored row.
func (r *rig) signUp(t *testing.T, username, code string) Affiliate {
	t.Helper()
	if _, err := r.svc.SignUp(context.Background(), signUpInput(username, code)); err != nil {
		t.Fatalf("sign up %s: %v", username, err)
	}
	a, ok := r.repo.byUsername(username)
	if !ok {
		t.Fatalf("no row for %s", username)
	}
	return a
}

func (m *memRepo) byUsername(username string) (Affiliate, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.rows {
		if a.Username == username && a.Status != StatusRejected {
			return a, true
		}
	}
	for _, a := range m.rows {
		if a.Username == username {
			return a, true
		}
	}
	return Affiliate{}, false
}

func TestSignUp_CreatesPending(t *testing.T) {
	r := newRig(t)
	in := signUpInput("rina", " rina ")
	in.Username = " Rina "
	out, err := r.svc.SignUp(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusPending {
		t.Fatalf("out: %+v", out)
	}
	a, ok := r.repo.byUsername("rina")
	if !ok || a.Status != StatusPending || a.RequestedCode != "RINA" || a.UserID != "" || a.Name != "Rina" ||
		a.Email != "rina@example.com" || a.Phone == "" || a.BankAccountNumber != "1234567890" || a.ID == "" {
		t.Fatalf("row: %+v", a)
	}
	if a.PasswordHash == "" || a.PasswordHash == testPassword ||
		bcrypt.CompareHashAndPassword([]byte(a.PasswordHash), []byte(testPassword)) != nil {
		t.Fatalf("password not hashed: %q", a.PasswordHash)
	}
	e, ok := r.audit.last("affiliate.sign_up")
	if !ok || e.EntityID != a.ID {
		t.Fatalf("audit: %+v", e)
	}
	if dump := fmt.Sprintf("%v", e.Diff); strings.Contains(dump, testPassword) || strings.Contains(dump, a.PasswordHash) ||
		strings.Contains(dump, "1234567890") {
		t.Fatalf("secret in audit: %s", dump)
	}
}

func TestSignUp_InvalidFields(t *testing.T) {
	r := newRig(t)
	for name, mut := range map[string]func(*SignUpInput){
		"username short":  func(in *SignUpInput) { in.Username = "ab" },
		"username chars":  func(in *SignUpInput) { in.Username = "rina sari" },
		"username long":   func(in *SignUpInput) { in.Username = strings.Repeat("a", 31) },
		"password short":  func(in *SignUpInput) { in.Password, in.PasswordConfirm = "short", "short" },
		"no name":         func(in *SignUpInput) { in.Name = " " },
		"bad email":       func(in *SignUpInput) { in.Email = "rina" },
		"no phone":        func(in *SignUpInput) { in.Phone = "" },
		"bad code":        func(in *SignUpInput) { in.Code = "a b!" },
		"bad bank number": func(in *SignUpInput) { in.BankAccountNumber = "12" },
	} {
		in := signUpInput("rina", "RINA")
		mut(&in)
		_, err := r.svc.SignUp(context.Background(), in)
		var ae *apperror.Error
		if !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity {
			t.Fatalf("%s: want 422, got %v", name, err)
		}
	}
	if len(r.repo.rows) != 0 {
		t.Fatalf("rows written: %d", len(r.repo.rows))
	}
}

func TestSignUp_PasswordMismatch(t *testing.T) {
	r := newRig(t)
	in := signUpInput("rina", "RINA")
	in.PasswordConfirm = "rahasia124"
	_, err := r.svc.SignUp(context.Background(), in)
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity || len(ae.Details) != 1 || ae.Details[0].Field != "password_confirm" {
		t.Fatalf("want 422 on password_confirm, got %v", err)
	}
}

func TestSignUp_UsernameTaken(t *testing.T) {
	r := newRig(t)
	r.signUp(t, "rina", "RINA")
	in := signUpInput("rina", "RINA2")
	in.Username = "RINA"
	_, err := r.svc.SignUp(context.Background(), in)
	wantErr(t, err, http.StatusConflict, apperror.ReasonAffiliateUsernameTaken)
	if !strings.Contains(err.Error(), "Username sudah dipakai.") {
		t.Fatalf("message: %v", err)
	}
}

func TestSignUp_CodeTaken(t *testing.T) {
	r := newRig(t)
	r.repo.vouchers["v1"] = pricing.Voucher{ID: "v1", Code: "HEMAT10", Type: pricing.VoucherManual, IsActive: true}
	_, err := r.svc.SignUp(context.Background(), signUpInput("rina", "hemat10"))
	wantErr(t, err, http.StatusConflict, apperror.ReasonAffiliateCodeTaken)

	r.signUp(t, "rina", "RINA")
	_, err = r.svc.SignUp(context.Background(), signUpInput("budi", "rina"))
	wantErr(t, err, http.StatusConflict, apperror.ReasonAffiliateCodeTaken)
}

func TestSignUp_Closed(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.SaveSettings(context.Background(), "admin1", SettingsInput{DefaultCommissionPercent: 10, DefaultDiscountAmount: 10000, Enabled: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	_, err := r.svc.SignUp(context.Background(), signUpInput("rina", "RINA"))
	wantErr(t, err, http.StatusForbidden, apperror.ReasonAffiliateClosed)
}

func TestSignUp_ReapplyAfterReject(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	first := r.signUp(t, "rina", "RINA")
	if err := r.svc.Reject(ctx, "admin1", first.ID, "kurang jelas"); err != nil {
		t.Fatal(err)
	}
	// wrong password: someone else trying to take the rejected username
	bad := signUpInput("rina", "RINAX")
	bad.Password, bad.PasswordConfirm = "salah-sekali", "salah-sekali"
	_, err := r.svc.SignUp(ctx, bad)
	wantErr(t, err, http.StatusConflict, apperror.ReasonAffiliateUsernameTaken)

	in := signUpInput("rina", "RINAB")
	in.Name, in.Email, in.PromoChannel, in.BankName, in.BankAccountNumber = "Rina Baru", "baru@example.com", "tiktok", "Mandiri", "9988776655"
	out, err := r.svc.SignUp(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusPending {
		t.Fatalf("out: %+v", out)
	}
	a, _ := r.repo.GetByID(ctx, first.ID)
	if a.Status != StatusPending || a.BankName != "Mandiri" || a.RequestedCode != "RINAB" || a.PromoChannel != "tiktok" ||
		a.Name != "Rina Baru" || a.Email != "baru@example.com" {
		t.Fatalf("row: %+v", a)
	}
	if len(r.repo.rows) != 1 {
		t.Fatalf("rows: %d", len(r.repo.rows))
	}
	if _, ok := r.audit.last("affiliate.reapply"); !ok {
		t.Fatal("reapply not audited")
	}
}

func TestSignUp_ReapplyOnlyWhileRejected(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if err := r.svc.Reject(ctx, "admin1", me.ID, "x"); err != nil {
		t.Fatal(err)
	}
	r.repo.onWrite = func() { r.repo.onWrite = nil; r.repo.setStatus(me.ID, StatusSuspended) }
	_, err := r.svc.SignUp(ctx, signUpInput("rina", "NEWC"))
	conflictMsg(t, err)
	if a, _ := r.repo.GetByID(ctx, me.ID); a.Status != StatusSuspended {
		t.Fatalf("status: %s", a.Status)
	}
}

func TestSignUp_ConcurrentSameUsername(t *testing.T) {
	r := newRig(t)
	// both sign-ups pass the service's pre-check before either writes: only the repository's
	// locked re-check can stop the second one.
	var arrived sync.WaitGroup
	arrived.Add(2)
	r.repo.onWrite = func() { arrived.Done(); arrived.Wait() }
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, code := range []string{"RINA1", "RINA2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = r.svc.SignUp(context.Background(), signUpInput("rina", code))
		}()
	}
	wg.Wait()
	ok, taken := 0, 0
	for _, err := range errs {
		var ae *apperror.Error
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ae) && ae.Reason == apperror.ReasonAffiliateUsernameTaken:
			taken++
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if ok != 1 || taken != 1 || len(r.repo.rows) != 1 {
		t.Fatalf("ok %d taken %d rows %d", ok, taken, len(r.repo.rows))
	}
}

func signIn(r *rig, username, password string) (MeOutput, string, error) {
	return r.svc.SignIn(context.Background(), SignInInput{Username: username, Password: password})
}

func TestSignIn_PendingForbidden(t *testing.T) {
	r := newRig(t)
	r.signUp(t, "rina", "RINA")
	_, token, err := signIn(r, "rina", testPassword)
	wantErr(t, err, http.StatusForbidden, apperror.ReasonAffiliatePending)
	if token != "" || !strings.Contains(err.Error(), "Pendaftaran kamu masih ditinjau.") {
		t.Fatalf("token %q err %v", token, err)
	}
	// a wrong password says nothing about the status
	_, _, err = signIn(r, "rina", "salah-sekali")
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonInvalidCredentials)
}

func TestSignIn_RejectedForbiddenWithNote(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	if err := r.svc.Reject(context.Background(), "admin1", me.ID, "Akun promosi tidak ditemukan"); err != nil {
		t.Fatal(err)
	}
	_, token, err := signIn(r, "rina", testPassword)
	wantErr(t, err, http.StatusForbidden, apperror.ReasonAffiliateRejected)
	var ae *apperror.Error
	errors.As(err, &ae)
	if token != "" || len(ae.Details) != 1 || ae.Details[0].Field != "note" || ae.Details[0].Message != "Akun promosi tidak ditemukan" {
		t.Fatalf("token %q details %+v", token, ae.Details)
	}
}

func TestSignIn_ActiveIssuesSession(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	out, token, err := signIn(r, " RINA ", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || out.ID != me.ID || out.Status != StatusActive || out.Username != "rina" || out.Name != "Rina" ||
		out.Code != "RINA" || out.Totals == nil {
		t.Fatalf("out %+v token %q", out, token)
	}
	a, err := r.svc.Authenticate(ctx, token)
	if err != nil || a.ID != me.ID {
		t.Fatalf("authenticate: %+v %v", a, err)
	}
}

func TestSignIn_SuspendedIssuesSession(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	ap, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{})
	if err != nil {
		t.Fatal(err)
	}
	_, before, err := signIn(r, "rina", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Suspend(ctx, "admin1", me.ID, "spam"); err != nil {
		t.Fatal(err)
	}
	out, token, err := signIn(r, "rina", testPassword)
	if err != nil || token == "" || out.Status != StatusSuspended || out.Link != "" {
		t.Fatalf("out %+v token %q err %v", out, token, err)
	}
	// a session issued before the suspension still reads the dashboard; the code stays off
	a, err := r.svc.Authenticate(ctx, before)
	if err != nil || a.Status != StatusSuspended {
		t.Fatalf("old session: %+v %v", a, err)
	}
	if _, err := r.svc.Me(ctx, a); err != nil {
		t.Fatal(err)
	}
	if v, _ := r.repo.GetVoucher(ctx, ap.VoucherID); v.IsActive {
		t.Fatalf("voucher reactivated: %+v", v)
	}
	// and may still fix the account they get paid to
	if _, err := r.svc.UpdateBank(ctx, a, UpdateBankInput{BankName: "BNI", BankAccountNumber: "5550001111", BankAccountHolder: "Rina"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.repo.GetByID(ctx, me.ID); got.Status != StatusSuspended || got.BankName != "BNI" {
		t.Fatalf("row: %+v", got)
	}
}

func TestSignIn_WrongPassword401(t *testing.T) {
	r := newRig(t)
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(context.Background(), "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ user, pass string }{{"rina", "salah-sekali"}, {"nobody", testPassword}, {"", ""}} {
		_, token, err := signIn(r, c.user, c.pass)
		wantErr(t, err, http.StatusUnauthorized, apperror.ReasonInvalidCredentials)
		if token != "" || !strings.Contains(err.Error(), "Username atau password salah.") {
			t.Fatalf("%v: token %q err %v", c, token, err)
		}
	}
}

func TestSignIn_LegacyRowWithoutPassword(t *testing.T) {
	r := newRig(t)
	r.repo.rows["legacy"] = Affiliate{ID: "legacy", UserID: r.rina.ID, Username: "lama", Status: StatusActive}
	_, _, err := signIn(r, "lama", "")
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonInvalidCredentials)
}

func TestAuthenticate_Rejects(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	_, token, err := signIn(r, "rina", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "garbage", token + "x", strings.Replace(token, ".", ".A", 1)} {
		_, err := r.svc.Authenticate(ctx, bad)
		wantErr(t, err, http.StatusUnauthorized, apperror.ReasonLoginRequired)
	}
	for _, st := range []Status{StatusPending, StatusRejected} {
		r.repo.setStatus(me.ID, st)
		_, err := r.svc.Authenticate(ctx, token)
		wantErr(t, err, http.StatusUnauthorized, apperror.ReasonLoginRequired)
	}
	r.repo.setStatus(me.ID, StatusActive)
	r.repo.mu.Lock()
	delete(r.repo.rows, me.ID) // archived (soft-deleted rows are invisible to the repository)
	r.repo.mu.Unlock()
	_, err = r.svc.Authenticate(ctx, token)
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonLoginRequired)

	// an expired token
	r2 := newRig(t)
	me2 := r2.signUp(t, "rina", "RINA")
	if _, err := r2.svc.Approve(ctx, "admin1", me2.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	_, token, _ = signIn(r2, "rina", testPassword)
	r2.signer.now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	_, err = r2.svc.Authenticate(ctx, token)
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonLoginRequired)
}

func TestSetPassword_EndsSessions(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if _, err := r.svc.Approve(ctx, "admin1", me.ID, ApproveInput{}); err != nil {
		t.Fatal(err)
	}
	_, token, err := signIn(r, "rina", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.SetPassword(ctx, "admin1", me.ID, "baru-rahasia-1"); err != nil {
		t.Fatal(err)
	}
	_, err = r.svc.Authenticate(ctx, token)
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonLoginRequired)
	_, _, err = signIn(r, "rina", testPassword)
	wantErr(t, err, http.StatusUnauthorized, apperror.ReasonInvalidCredentials)
	if _, _, err := signIn(r, "rina", "baru-rahasia-1"); err != nil {
		t.Fatal(err)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	if a.PasswordChangedAt == nil || a.Status != StatusActive {
		t.Fatalf("row: %+v", a)
	}
	// length rules apply; unknown affiliate is 404
	err = r.svc.SetPassword(ctx, "admin1", me.ID, "short")
	var ae *apperror.Error
	if !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity {
		t.Fatalf("short password: %v", err)
	}
	wantErr(t, r.svc.SetPassword(ctx, "admin1", "nope", "baru-rahasia-1"), http.StatusNotFound, "")
}

func TestSetPassword_AuditHasNoSecret(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	if err := r.svc.SetPassword(ctx, "admin7", me.ID, "baru-rahasia-1"); err != nil {
		t.Fatal(err)
	}
	e, ok := r.audit.last("affiliate.set_password")
	if !ok || e.ActorType != "admin" || e.ActorID != "admin7" || e.EntityID != me.ID {
		t.Fatalf("audit: %+v", e)
	}
	a, _ := r.repo.GetByID(ctx, me.ID)
	dump := fmt.Sprintf("%v", e.Diff)
	if strings.Contains(dump, "baru-rahasia-1") || strings.Contains(dump, a.PasswordHash) || strings.Contains(dump, "$2") {
		t.Fatalf("secret in audit: %s", dump)
	}
}

func TestOwnerOf_UsesAffiliateContact(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	me := r.signUp(t, "rina", "RINA")
	u, err := r.svc.OwnerOf(ctx, me.ID)
	if err != nil || u.ID != "" || u.Email != "rina@example.com" || u.Phone != me.Phone || u.Name != "Rina" {
		t.Fatalf("%+v %v", u, err)
	}
	// a row linked to a customer account (from the old flow) also carries the user id
	r.repo.rows["legacy"] = Affiliate{ID: "legacy", UserID: r.rina.ID, Status: StatusActive}
	u, err = r.svc.OwnerOf(ctx, "legacy")
	if err != nil || u.ID != r.rina.ID || u.Email != r.rina.Email || u.Phone != r.rina.Phone {
		t.Fatalf("legacy: %+v %v", u, err)
	}
	r.repo.rows["own"] = Affiliate{ID: "own", UserID: r.rina.ID, Email: "own@example.com", Phone: "0899", Status: StatusActive}
	u, err = r.svc.OwnerOf(ctx, "own")
	if err != nil || u.ID != r.rina.ID || u.Email != "own@example.com" || u.Phone != "0899" {
		t.Fatalf("own contact: %+v %v", u, err)
	}
	_, err = r.svc.OwnerOf(ctx, "nope")
	wantErr(t, err, 404, "")
	var _ user.User = u
}
