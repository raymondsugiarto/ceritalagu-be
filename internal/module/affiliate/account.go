package affiliate

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/auth"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/user"
)

// Field limits of the affiliate account columns.
const (
	maxNameLen  = 100
	maxEmailLen = 255
)

var (
	emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	phonePattern = regexp.MustCompile(`^\+?[0-9]{6,20}$`)
)

// bcryptCost is a var so tests can lower it.
var bcryptCost = 12

// dummyHash is compared against when no account matches, so an unknown username takes as long as a
// wrong password.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcryptCost)

func hashPassword(plain string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(h), nil
}

// passwordMatches reports whether plain matches hash. An empty hash (a row without a password) is
// checked against dummyHash and never matches.
func passwordMatches(hash, plain string) bool {
	h := []byte(hash)
	if len(h) == 0 {
		h = dummyHash
	}
	return bcrypt.CompareHashAndPassword(h, []byte(plain)) == nil && hash != ""
}

func errLoginRequired() *apperror.Error {
	return apperror.Unauthorized("Silakan masuk terlebih dahulu.").WithReason(apperror.ReasonLoginRequired)
}

func errBadLogin() *apperror.Error {
	return apperror.Unauthorized("Username atau password salah.").WithReason(apperror.ReasonInvalidCredentials)
}

func usernameTakenErr() *apperror.Error {
	return apperror.Conflict("Username sudah dipakai.").WithReason(apperror.ReasonAffiliateUsernameTaken)
}

// rejectedErr carries the admin's note as the "note" error detail.
func rejectedErr(note string) *apperror.Error {
	e := apperror.Forbidden("Pendaftaran kamu ditolak.").WithReason(apperror.ReasonAffiliateRejected)
	if note = strings.TrimSpace(note); note != "" {
		e.Details = []apperror.ErrorDetail{{Field: "note", Message: note, Reason: apperror.ReasonAffiliateRejected}}
	}
	return e
}

// signUpFields are the validated, normalised sign-up values.
type signUpFields struct {
	name, email, phone, username, code, promo, bankName, number, holder string
}

// SignUp creates a pending affiliate account. A rejected applicant who signs up again with the same
// username and the right password gets the same row back, reset to pending with the new details; a
// wrong password is "Username sudah dipakai.".
func (s *Service) SignUp(ctx context.Context, in SignUpInput) (SignUpOutput, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return SignUpOutput{}, err
	}
	if !st.Enabled {
		return SignUpOutput{}, apperror.Forbidden("Pendaftaran afiliasi sedang ditutup.").WithReason(apperror.ReasonAffiliateClosed)
	}
	f, err := validateSignUp(in)
	if err != nil {
		return SignUpOutput{}, err
	}
	rows, err := s.repo.ListByUsername(ctx, f.username)
	if err != nil {
		return SignUpOutput{}, apperror.Internal(err)
	}
	var reopen *Affiliate
	for _, x := range rows {
		if x.Status != StatusRejected {
			return SignUpOutput{}, usernameTakenErr()
		}
	}
	for i := range rows {
		if passwordMatches(rows[i].PasswordHash, in.Password) {
			reopen = &rows[i]
			break
		}
	}
	if len(rows) > 0 && reopen == nil {
		return SignUpOutput{}, usernameTakenErr()
	}
	selfID := ""
	if reopen != nil {
		selfID = reopen.ID
	}
	if err := s.ensureCodeFree(ctx, f.code, selfID); err != nil {
		return SignUpOutput{}, err
	}
	now := s.now()
	var a Affiliate
	if reopen != nil {
		a = *reopen
	} else {
		hash, err := hashPassword(in.Password)
		if err != nil {
			return SignUpOutput{}, apperror.Internal(err)
		}
		a = Affiliate{ID: uuid.NewString(), Username: f.username, PasswordHash: hash, PasswordChangedAt: &now, CreatedAt: now}
	}
	a.Name, a.Email, a.Phone = f.name, f.email, f.phone
	a.RequestedCode, a.Status, a.PromoChannel = f.code, StatusPending, f.promo
	a.BankName, a.BankAccountNumber, a.BankAccountHolder = f.bankName, f.number, f.holder
	a.BankUpdatedAt = &now
	a.CommissionPercent, a.VoucherID, a.ApprovedAt, a.ApprovedBy = nil, "", nil, ""
	a.UpdatedAt = now
	if reopen != nil {
		err = s.repo.Reopen(ctx, a)
	} else {
		err = s.repo.Create(ctx, a)
	}
	if err != nil {
		return SignUpOutput{}, mapWriteErr(err)
	}
	action := "affiliate.sign_up"
	if reopen != nil {
		action = "affiliate.reapply"
	}
	s.record(ctx, "affiliate", a.ID, action, "affiliate", a.ID, map[string]any{
		"username": a.Username, "name": a.Name, "code": a.RequestedCode, "promo_channel": a.PromoChannel,
		"bank_name": a.BankName, "bank_account": MaskAccount(a.BankAccountNumber)})
	return SignUpOutput{Status: a.Status}, nil
}

// SignIn checks username + password. Wrong username or password is a 401; a correct password on a
// pending or rejected account is a 403 (affiliate_pending / affiliate_rejected with the admin note);
// active and suspended accounts get the dashboard and a session token.
func (s *Service) SignIn(ctx context.Context, in SignInInput) (MeOutput, string, error) {
	username := NormalizeUsername(in.Username)
	var rows []Affiliate
	if usernamePattern.MatchString(username) {
		var err error
		if rows, err = s.repo.ListByUsername(ctx, username); err != nil {
			return MeOutput{}, "", apperror.Internal(err)
		}
	}
	// The live (non-rejected) account owns the username; rejected rows are only tried after it.
	ordered := make([]Affiliate, 0, len(rows))
	for _, x := range rows {
		if x.Status != StatusRejected {
			ordered = append(ordered, x)
		}
	}
	for _, x := range rows {
		if x.Status == StatusRejected {
			ordered = append(ordered, x)
		}
	}
	var match *Affiliate
	tried := false
	for i := range ordered {
		if ordered[i].PasswordHash == "" {
			continue
		}
		tried = true
		if passwordMatches(ordered[i].PasswordHash, in.Password) {
			match = &ordered[i]
			break
		}
	}
	if !tried {
		passwordMatches("", in.Password) // same time as a wrong password
	}
	if match == nil {
		return MeOutput{}, "", errBadLogin()
	}
	switch match.Status {
	case StatusPending:
		return MeOutput{}, "", apperror.Forbidden("Pendaftaran kamu masih ditinjau.").WithReason(apperror.ReasonAffiliatePending)
	case StatusRejected:
		return MeOutput{}, "", rejectedErr(match.Note)
	case StatusActive, StatusSuspended:
	default:
		return MeOutput{}, "", errBadLogin()
	}
	if s.signer == nil {
		return MeOutput{}, "", apperror.Internal(errors.New("affiliate: no session signer"))
	}
	out, err := s.Me(ctx, *match)
	if err != nil {
		return MeOutput{}, "", err
	}
	return out, s.signer.Issue(*match), nil
}

// Authenticate turns a session token into the signed-in affiliate. The row is loaded on every call,
// so a password change, a rejection or an archived row ends the session at once. Active and
// suspended affiliates pass (a suspended one reads the earnings-only dashboard); anything else is
// the 401 login_required.
func (s *Service) Authenticate(ctx context.Context, token string) (Affiliate, error) {
	if token == "" || s.signer == nil {
		return Affiliate{}, errLoginRequired()
	}
	c, err := s.signer.parse(token)
	if err != nil {
		return Affiliate{}, errLoginRequired().Wrap(err)
	}
	a, err := s.repo.GetByID(ctx, c.AffiliateID)
	if errors.Is(err, ErrNotFound) {
		return Affiliate{}, errLoginRequired().Wrap(err)
	}
	if err != nil {
		return Affiliate{}, apperror.Internal(err)
	}
	if (a.Status != StatusActive && a.Status != StatusSuspended) || !c.matches(a) {
		return Affiliate{}, errLoginRequired()
	}
	return a, nil
}

// SetPassword is the admin's "forgotten password" tool: it sets a new password, which ends every
// session of the affiliate. The audit entry carries no password or hash.
func (s *Service) SetPassword(ctx context.Context, actorID, id, password string) error {
	if err := validatePassword(password, "password"); err != nil {
		return err
	}
	a, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return apperror.Internal(err)
	}
	now := s.now()
	if err := s.repo.SetPassword(ctx, a.ID, hash, now); err != nil {
		return mapWriteErr(err)
	}
	s.record(ctx, "admin", actorID, "affiliate.set_password", "affiliate", a.ID, map[string]any{
		"username": a.Username, "password_changed_at": now})
	return nil
}

// contactOf returns the affiliate's contact details as a user.User: the row's own name, email and
// phone, and, for a row linked to a customer account (old flow), that user's ID plus any detail the
// row lacks. A linked user that no longer exists leaves just the row's values.
func (s *Service) contactOf(ctx context.Context, a Affiliate) (contact, linked user.User, err error) {
	contact = user.User{ID: a.UserID, Name: a.Name, Email: a.Email, Phone: a.Phone}
	if a.UserID == "" {
		return contact, user.User{}, nil
	}
	linked, err = s.users.GetByID(ctx, a.UserID)
	if errors.Is(err, user.ErrNotFound) {
		return contact, user.User{}, nil
	}
	if err != nil {
		return contact, user.User{}, err
	}
	if contact.Name == "" {
		contact.Name = linked.Name
	}
	if contact.Email == "" {
		contact.Email = linked.Email
	}
	if contact.Phone == "" {
		contact.Phone = linked.Phone
	}
	return contact, linked, nil
}

func validateSignUp(in SignUpInput) (signUpFields, error) {
	f := signUpFields{
		name: strings.TrimSpace(in.Name), email: strings.ToLower(strings.TrimSpace(in.Email)),
		phone:    strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(in.Phone)),
		username: NormalizeUsername(in.Username), promo: strings.TrimSpace(in.PromoChannel),
		bankName: strings.TrimSpace(in.BankName), holder: strings.TrimSpace(in.BankAccountHolder),
	}
	var details []apperror.ErrorDetail
	add := func(field, msg, reason string) {
		details = append(details, apperror.ErrorDetail{Field: field, Message: msg, Reason: reason})
	}
	if f.name == "" {
		add("name", "wajib diisi", apperror.ReasonRequired)
	} else if utf8.RuneCountInString(f.name) > maxNameLen {
		add("name", fmt.Sprintf("Maksimal %d karakter.", maxNameLen), apperror.ReasonAboveMax)
	}
	if len(f.email) > maxEmailLen || !emailPattern.MatchString(f.email) {
		add("email", "Email tidak valid.", apperror.ReasonInvalidEmail)
	}
	if !phonePattern.MatchString(f.phone) {
		add("phone", "Nomor HP tidak valid.", apperror.ReasonInvalidFormat)
	}
	if !usernamePattern.MatchString(f.username) {
		add("username", "3-30 karakter: huruf kecil, angka, titik atau garis bawah.", apperror.ReasonInvalidFormat)
	}
	if err := validatePassword(in.Password, "password"); err != nil {
		var ae *apperror.Error
		if errors.As(err, &ae) {
			details = append(details, ae.Details...)
		}
	} else if in.PasswordConfirm != in.Password {
		add("password_confirm", "Konfirmasi password tidak sama.", apperror.ReasonInvalidFormat)
	}
	if utf8.RuneCountInString(f.promo) > 500 {
		add("promo_channel", "Maksimal 500 karakter.", apperror.ReasonAboveMax)
	}
	f.code = pricing.NormalizeCode(in.Code)
	if !codePattern.MatchString(f.code) {
		add("code", "3-30 karakter: huruf, angka, - atau _ (mis. RINA)", apperror.ReasonInvalidFormat)
	}
	number, err := validateBank(f.bankName, in.BankAccountNumber, f.holder)
	if err != nil {
		var ae *apperror.Error
		if errors.As(err, &ae) {
			details = append(details, ae.Details...)
		}
	}
	f.number = number
	if len(details) > 0 {
		return signUpFields{}, apperror.Validation(details)
	}
	return f, nil
}

// validatePassword applies the customer password rules (auth package constants) to field.
func validatePassword(p, field string) error {
	var msg, reason string
	switch {
	case len(p) < auth.MinPasswordLength:
		msg, reason = fmt.Sprintf("Minimal %d karakter.", auth.MinPasswordLength), apperror.ReasonPasswordTooShort
	case len(p) > auth.MaxPasswordLength:
		msg, reason = fmt.Sprintf("Maksimal %d karakter.", auth.MaxPasswordLength), apperror.ReasonPasswordTooLong
	case strings.TrimSpace(p) == "":
		msg, reason = "Password tidak boleh hanya spasi.", apperror.ReasonPasswordBlank
	}
	if msg != "" {
		return apperror.Validation([]apperror.ErrorDetail{{Field: field, Message: msg, Reason: reason}})
	}
	return nil
}
