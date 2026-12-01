package payment

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/affiliate"
	"github.com/yourorg/music-api/internal/module/guest"
	"github.com/yourorg/music-api/internal/module/notification"
	"github.com/yourorg/music-api/internal/module/payment/doku"
	"github.com/yourorg/music-api/internal/module/pricing"
	"github.com/yourorg/music-api/internal/module/song"
	"github.com/yourorg/music-api/internal/module/user"
)

// Repository is the order store (GormRepository).
type Repository interface {
	Create(ctx context.Context, o Order) error
	Update(ctx context.Context, o Order) error
	Get(ctx context.Context, id string) (Order, error)
	GetByInvoice(ctx context.Context, invoice string) (Order, error)
	InvoiceTaken(ctx context.Context, invoice string) (bool, error)
	OpenForSong(ctx context.Context, songID string, now time.Time) (Order, error)
	MarkPaid(ctx context.Context, id, method string, payload map[string]any, at time.Time) (bool, error)
	CountPaid(ctx context.Context, userID string) (int64, error)
	// CreateWithVoucher inserts o under a lock on voucher v, re-checking v's limits (ErrVoucherUsed,
	// ErrVoucherExhausted): affiliate vouchers skip the once-per-user rule, unlimited ones the quota.
	CreateWithVoucher(ctx context.Context, o Order, v pricing.Voucher, now time.Time) error
	VoucherUsage(ctx context.Context, voucherID, userID string, now time.Time) (total, byUser int64, err error)
}

// Pricing gives the current prices and checks voucher codes (pricing.Service).
type Pricing interface {
	Prices(ctx context.Context) (pricing.Prices, error)
	UsableVoucher(ctx context.Context, code string, now time.Time) (pricing.Voucher, error)
	// PublicPromo is the voucher promoted on the landing banner; ErrNotFound when there is none.
	PublicPromo(ctx context.Context) (pricing.PublicVoucherOutput, error)
}

// Songs reads and unlocks songs (song.Service).
type Songs interface {
	Owned(ctx context.Context, v guest.Visitor, id string) (song.Song, error)
	Unlock(ctx context.Context, id, ownerUserID string, at time.Time) error
}

// Users reads the buyer and moves them through the funnel (user.GormRepository).
type Users interface {
	GetByID(ctx context.Context, id string) (user.User, error)
	Promote(ctx context.Context, id string, t user.Type) error
}

// Gateway is DOKU Checkout (doku.Client). nil when payments are not configured.
type Gateway interface {
	CreateCheckout(ctx context.Context, r doku.CheckoutRequest) (doku.CheckoutResult, error)
	CheckStatus(ctx context.Context, invoiceNumber string) (doku.StatusResult, error)
	VerifyNotification(h http.Header, target string, body []byte) bool
}

// Receipts emails the buyer once an order is paid (notification.ReceiptService). Optional.
type Receipts interface {
	PaymentSucceeded(ctx context.Context, o notification.PaidOrder) error
}

// Affiliates blocks self-use of affiliate codes and records commissions (affiliate.Service). Optional.
type Affiliates interface {
	OwnerOf(ctx context.Context, affiliateID string) (user.User, error)
	Earn(ctx context.Context, in affiliate.EarnInput) error
}

// receiptTimeout bounds the background send (Brevo retries included).
const receiptTimeout = 2 * time.Minute

// Settings are the payment rules from payment.yml. Prices come from Pricing.
type Settings struct {
	OrderTTL      time.Duration
	PublicBaseURL string // customer site; DOKU returns the buyer to <it>/songs/<song_id>?order=<id>
	NotifyPath    string // signed path of the DOKU Notification URL
}

// Service holds the checkout rules.
type Service struct {
	repo       Repository
	songs      Songs
	users      Users
	pricing    Pricing
	gateway    Gateway
	receipts   Receipts
	affiliates Affiliates
	cfg        Settings
	log        *slog.Logger
	now        func() time.Time
}

// NewService builds the service. gateway may be nil: checkout then answers 503.
func NewService(repo Repository, songs Songs, users Users, prices Pricing, gateway Gateway, cfg Settings, log *slog.Logger) *Service {
	return &Service{repo: repo, songs: songs, users: users, pricing: prices, gateway: gateway, cfg: cfg, log: log,
		now: func() time.Time { return time.Now().UTC() }}
}

// WithReceipts turns on the "payment succeeded" email. nil leaves it off.
func (s *Service) WithReceipts(r Receipts) *Service {
	s.receipts = r
	return s
}

// WithAffiliates turns on the affiliate self-use check and commissions. nil leaves them off.
func (s *Service) WithAffiliates(a Affiliates) *Service {
	s.affiliates = a
	return s
}

var errDisabled = apperror.Unavailable("Pembayaran belum tersedia. Silakan coba lagi nanti.", errors.New("payment gateway not configured")).WithReason(apperror.ReasonPaymentUnavailable)

// Pricing is shown next to the unlock button: normal price struck through, sale price below.
func (s *Service) Pricing(ctx context.Context) (PricingOutput, error) {
	p, err := s.pricing.Prices(ctx)
	if err != nil {
		return PricingOutput{}, err
	}
	out := PricingOutput{UnlockPrice: p.Sale, NormalPrice: p.Normal, SalePrice: p.Sale, Currency: "IDR",
		Enabled: s.gateway != nil}
	// The landing banner shows the promoted voucher; no promo is not an error.
	if promo, err := s.pricing.PublicPromo(ctx); err == nil {
		out.Promo = &PromoOutput{Code: promo.Code, DiscountAmount: promo.DiscountAmount, Total: promo.Total,
			NormalPrice: promo.NormalPrice, SalePrice: promo.SalePrice, Currency: promo.Currency,
			ExpiresAt: promo.ExpiresAt}
	} else if !isNotFound(err) {
		return PricingOutput{}, err
	}
	return out, nil
}

// isNotFound reports whether err is the "no promo" case (nothing promoted or nothing usable).
func isNotFound(err error) bool {
	var ae *apperror.Error
	return errors.As(err, &ae) && ae.Code == apperror.CodeNotFound
}

// quote is what a checkout of the visitor's song would charge.
type quote struct {
	song     song.Song
	buyer    user.User
	prices   pricing.Prices
	voucher  *pricing.Voucher
	discount int64
	total    int64
}

// Quote checks voucherCode against the visitor's song without creating an order.
func (s *Service) Quote(ctx context.Context, v guest.Visitor, songID, voucherCode string) (QuoteOutput, error) {
	now := s.now()
	q, err := s.quote(ctx, v, songID, voucherCode, now)
	if err != nil {
		return QuoteOutput{}, err
	}
	if q.voucher != nil {
		var held int64
		if open, err := s.repo.OpenForSong(ctx, q.song.ID, now); err == nil && open.VoucherID == q.voucher.ID {
			held = 1 // their own pending order for this song already holds it
		}
		if err := s.checkVoucherLimits(ctx, q, held, now); err != nil {
			return QuoteOutput{}, err
		}
	}
	return toQuoteOutput(q), nil
}

func (s *Service) quote(ctx context.Context, v guest.Visitor, songID, voucherCode string, now time.Time) (quote, error) {
	sg, err := s.songs.Owned(ctx, v, songID)
	if err != nil {
		return quote{}, err
	}
	if sg.IsUnlocked {
		return quote{}, apperror.Conflict("Lagu ini sudah terbuka penuh.").WithReason(apperror.ReasonSongAlreadyUnlocked)
	}
	if sg.OwnerUserID == "" {
		return quote{}, apperror.Conflict("Isi email dan nomor HP dulu sebelum membeli lagu.").WithReason(apperror.ReasonContactDetailsMissing)
	}
	buyer, err := s.users.GetByID(ctx, sg.OwnerUserID)
	if err != nil {
		return quote{}, apperror.Internal(err)
	}
	if buyer.Status == user.StatusSuspended {
		return quote{}, apperror.Forbidden("Akun ini dinonaktifkan.").WithReason(apperror.ReasonAccountDisabled)
	}
	p, err := s.pricing.Prices(ctx)
	if err != nil {
		return quote{}, err
	}
	q := quote{song: sg, buyer: buyer, prices: p}
	if strings.TrimSpace(voucherCode) != "" {
		vc, err := s.pricing.UsableVoucher(ctx, voucherCode, now)
		if err != nil {
			return quote{}, err
		}
		q.voucher = &vc
		if err := s.checkSelfUse(ctx, buyer, vc); err != nil {
			return quote{}, err
		}
	}
	q.discount, q.total = pricing.Quote(p, q.voucher)
	return q, nil
}

var errSelfUse = apperror.BadRequest("Kode ini milikmu sendiri, tidak bisa dipakai.").WithReason(apperror.ReasonAffiliateSelfUse)

// checkSelfUse rejects an affiliate code used by its own affiliate: the same account, or another
// account with the same email or phone. Off when affiliates are not wired.
func (s *Service) checkSelfUse(ctx context.Context, buyer user.User, v pricing.Voucher) error {
	if v.Type != pricing.VoucherAffiliate || s.affiliates == nil {
		return nil
	}
	owner, err := s.affiliates.OwnerOf(ctx, v.AffiliateID)
	if isNotFound(err) {
		// Nobody behind the code to compare with; the voucher itself is still usable.
		s.log.Warn("affiliate voucher without owner", "voucher_id", v.ID, "affiliate_id", v.AffiliateID)
		return nil
	}
	if err != nil {
		return err
	}
	if sameUser(owner, buyer) {
		return errSelfUse
	}
	return nil
}

// sameUser reports whether a and b are one person: same id, same email (case-insensitive) or same
// phone (Indonesian prefixes +62 / 62 / 0 ignored). Empty values never match.
func sameUser(a, b user.User) bool {
	if a.ID != "" && a.ID == b.ID {
		return true
	}
	if ea, eb := strings.ToLower(strings.TrimSpace(a.Email)), strings.ToLower(strings.TrimSpace(b.Email)); ea != "" && ea == eb {
		return true
	}
	pa, pb := phoneKey(a.Phone), phoneKey(b.Phone)
	return pa != "" && pa == pb
}

// phoneKey is the national part of a phone number: "+62 812-3456", "628123456" and "08123456" all
// give "8123456".
func phoneKey(p string) string {
	p = strings.TrimPrefix(user.NormalizePhone(p), "+")
	switch {
	case strings.HasPrefix(p, "62"):
		p = p[2:]
	case strings.HasPrefix(p, "0"):
		p = p[1:]
	}
	return p
}

// checkVoucherLimits reports quota and per-user limits without locking (the final check is in
// Repository.CreateWithVoucher). held is 1 when an open order of this song already uses the voucher
// and will be replaced: that use does not count.
func (s *Service) checkVoucherLimits(ctx context.Context, q quote, held int64, now time.Time) error {
	total, byUser, err := s.repo.VoucherUsage(ctx, q.voucher.ID, q.buyer.ID, now)
	if err != nil {
		return apperror.Internal(err)
	}
	return voucherLimits(*q.voucher, total-held, byUser-held)
}

// voucherLimits applies the voucher rules to its live uses (total, and by this buyer). Manual
// vouchers: once per buyer, up to quota. Affiliate vouchers are reusable by the same buyer, and
// unlimited when quota is 0.
func voucherLimits(v pricing.Voucher, total, byUser int64) error {
	used := byUser > 0 && v.Type != pricing.VoucherAffiliate
	exhausted := !v.Unlimited() && total >= int64(v.Quota)
	return voucherLimitErr(used, exhausted)
}

func voucherLimitErr(used, exhausted bool) error {
	switch {
	case used:
		return apperror.Conflict("Voucher ini sudah kamu pakai.").WithReason(apperror.ReasonVoucherAlreadyUsed)
	case exhausted:
		return apperror.Conflict("Kuota voucher ini sudah habis.").WithReason(apperror.ReasonVoucherQuotaExhausted)
	}
	return nil
}

// Checkout opens (or reuses) a DOKU payment page for the visitor's song, with an optional voucher.
func (s *Service) Checkout(ctx context.Context, v guest.Visitor, songID, voucherCode string) (CheckoutOutput, error) {
	now := s.now()
	q, err := s.quote(ctx, v, songID, voucherCode, now)
	if err != nil {
		return CheckoutOutput{}, err
	}
	if s.gateway == nil && q.total > 0 {
		return CheckoutOutput{}, errDisabled
	}
	sg, buyer := q.song, q.buyer

	// A pending order still inside its payment window is reused when it charges the same: the customer
	// gets the same DOKU page. One with another voucher or an old price is closed and replaced.
	var reusable *Order
	if open, err := s.repo.OpenForSong(ctx, sg.ID, now); err == nil {
		if open.Amount == q.total && open.VoucherCode == voucherCodeOf(q) {
			return toCheckoutOutput(open), nil
		}
		reusable = &open
	} else if !errors.Is(err, ErrNotFound) {
		return CheckoutOutput{}, apperror.Internal(err)
	}
	if q.voucher != nil {
		var held int64
		if reusable != nil && reusable.VoucherID == q.voucher.ID {
			held = 1 // same voucher at an old price: replacing the order frees its use
		}
		if err := s.checkVoucherLimits(ctx, q, held, now); err != nil {
			return CheckoutOutput{}, err
		}
	}
	if reusable != nil {
		reusable.Status, reusable.UpdatedAt = StatusExpired, now
		if err := s.repo.Update(ctx, *reusable); err != nil {
			return CheckoutOutput{}, apperror.Internal(err)
		}
	}

	invoice, err := s.newInvoice(ctx, now)
	if err != nil {
		return CheckoutOutput{}, apperror.Internal(err)
	}
	expires := now.Add(s.cfg.OrderTTL)
	o := Order{
		ID: uuid.NewString(), InvoiceNumber: invoice, UserID: buyer.ID, SongID: sg.ID, GuestSessionID: v.SessionID,
		Gateway: GatewayDoku, Amount: q.total, NormalPrice: q.prices.Normal, SalePrice: q.prices.Sale,
		VoucherDiscount: q.discount, Currency: "IDR", Status: StatusPending,
		ExpiresAt: &expires, CreatedAt: now, UpdatedAt: now,
	}
	if q.voucher != nil {
		o.VoucherID, o.VoucherCode = q.voucher.ID, q.voucher.Code
		err = s.repo.CreateWithVoucher(ctx, o, *q.voucher, now)
		if lim := voucherLimitErr(errors.Is(err, ErrVoucherUsed), errors.Is(err, ErrVoucherExhausted)); lim != nil {
			return CheckoutOutput{}, lim
		}
	} else {
		err = s.repo.Create(ctx, o)
	}
	if err != nil {
		return CheckoutOutput{}, apperror.Internal(err)
	}
	// Starting a checkout is strong buying intent.
	if err := s.users.Promote(ctx, buyer.ID, user.TypeProspect); err != nil {
		s.log.Warn("promote buyer to prospect", "user_id", buyer.ID, "err", err)
	}

	// A fully discounted order owes nothing: settle it here instead of sending the buyer to DOKU.
	// PaymentURL is the result page, so the client's redirect still lands on the unlocked song.
	if o.Amount == 0 {
		o.PaymentURL = s.returnURL(sg.ID, o.ID)
		o, err = s.apply(ctx, o, doku.StatusResult{Status: doku.StatusSuccess, Channel: "FREE"}, false)
		if err != nil {
			return CheckoutOutput{}, err
		}
		if err := s.repo.Update(ctx, o); err != nil {
			return CheckoutOutput{}, apperror.Internal(err)
		}
		return toCheckoutOutput(o), nil
	}

	item := "Full lagu: " + sg.Title
	if o.VoucherCode != "" {
		item += " (voucher " + o.VoucherCode + ")"
	}
	res, err := s.gateway.CreateCheckout(ctx, doku.CheckoutRequest{
		InvoiceNumber: invoice, Amount: o.Amount, DueMinutes: max(int(s.cfg.OrderTTL.Minutes()), 1),
		CallbackURL: s.returnURL(sg.ID, o.ID), ItemName: item,
		CustomerID: buyer.ID, CustomerName: displayName(buyer), CustomerEmail: buyer.Email, CustomerPhone: buyer.Phone,
	})
	if err != nil {
		o.Status, o.UpdatedAt = StatusFailed, s.now()
		o.GatewayResponse = map[string]any{"error": err.Error()}
		if saveErr := s.repo.Update(ctx, o); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
		return CheckoutOutput{}, apperror.Unavailable("Halaman pembayaran tidak bisa dibuka. Coba lagi sebentar lagi.", err).WithReason(apperror.ReasonCheckoutUnavailable)
	}
	o.PaymentURL, o.GatewayRequestID, o.GatewayResponse, o.UpdatedAt = res.PaymentURL, res.RequestID, res.Raw, s.now()
	if err := s.repo.Update(ctx, o); err != nil {
		return CheckoutOutput{}, apperror.Internal(err)
	}
	return toCheckoutOutput(o), nil
}

func voucherCodeOf(q quote) string {
	if q.voucher == nil {
		return ""
	}
	return q.voucher.Code
}

// GetOrder returns the visitor's order. A pending order is checked with DOKU first, so the result page
// shows "paid" right away even when the notification has not arrived (or cannot reach a dev machine).
func (s *Service) GetOrder(ctx context.Context, v guest.Visitor, id string) (OrderOutput, error) {
	o, err := s.repo.Get(ctx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && o.GuestSessionID != v.SessionID) {
		return OrderOutput{}, apperror.NotFound("payment order not found")
	}
	if err != nil {
		return OrderOutput{}, apperror.Internal(err)
	}
	if o.Status == StatusPending && s.gateway != nil && o.PaymentURL != "" {
		st, err := s.gateway.CheckStatus(ctx, o.InvoiceNumber)
		switch {
		case err == nil:
			if o, err = s.apply(ctx, o, st, false); err != nil {
				return OrderOutput{}, err
			}
		case errors.Is(err, doku.ErrNotFound):
			// The customer has not picked a payment method yet.
		default:
			s.log.Warn("doku status check", "order_id", o.ID, "err", err)
		}
	}
	if o.Status == StatusPending && o.ExpiresAt != nil && s.now().After(*o.ExpiresAt) {
		o.Status, o.UpdatedAt = StatusExpired, s.now()
		if err := s.repo.Update(ctx, o); err != nil {
			return OrderOutput{}, apperror.Internal(err)
		}
	}
	return toOrderOutput(o), nil
}

// HandleNotification processes a DOKU HTTP notification. Unsigned or unknown notifications are rejected.
func (s *Service) HandleNotification(ctx context.Context, h http.Header, body []byte) error {
	if s.gateway == nil {
		return errDisabled
	}
	if !s.gateway.VerifyNotification(h, s.cfg.NotifyPath, body) {
		return apperror.Unauthorized("invalid signature")
	}
	st, err := doku.ParseResult(body)
	if err != nil {
		return apperror.BadRequest("invalid notification body")
	}
	o, err := s.repo.GetByInvoice(ctx, st.InvoiceNumber)
	if errors.Is(err, ErrNotFound) {
		return apperror.NotFound("unknown invoice number")
	}
	if err != nil {
		return apperror.Internal(err)
	}
	s.log.Info("doku notification", "order_id", o.ID, "invoice", o.InvoiceNumber, "status", st.Status, "channel", st.Channel)
	_, err = s.apply(ctx, o, st, true)
	return err
}

// apply moves the order to DOKU's status. On SUCCESS it is marked paid (once), the song is unlocked
// and the buyer promoted; both are idempotent, so they run again on every SUCCESS in case an earlier
// attempt failed half-way.
func (s *Service) apply(ctx context.Context, o Order, st doku.StatusResult, fromNotification bool) (Order, error) {
	now := s.now()
	switch st.Status {
	case doku.StatusSuccess:
		if st.Amount != 0 && st.Amount != o.Amount {
			s.log.Error("doku amount mismatch", "order_id", o.ID, "want", o.Amount, "got", st.Amount)
			return o, apperror.Conflict("amount mismatch")
		}
		var payload map[string]any
		if fromNotification {
			payload = st.Raw
		}
		changed, err := s.repo.MarkPaid(ctx, o.ID, st.Channel, payload, now)
		if err != nil {
			return o, apperror.Internal(err)
		}
		if o.Status != StatusPaid {
			o.Status, o.PaidAt, o.PaymentMethod = StatusPaid, &now, st.Channel
		}
		if err := s.fulfil(ctx, o, now); err != nil {
			return o, err
		}
		// Only the call that flipped the order to paid sends the receipt: the notification and the
		// status check both land here, and either may repeat. It goes before the commission, whose
		// failure must not lose it (retries arrive with changed == false).
		if changed {
			s.sendReceipt(ctx, o, st.Channel, now)
		}
		// The commission is idempotent per order, so it runs on every SUCCESS like fulfil: a first
		// attempt that failed heals on the next notification or status check. Only DOKU's
		// notification fails on it (DOKU retries); the customer's status check still shows the paid
		// order.
		if err := s.earn(ctx, o, now); err != nil && fromNotification {
			return o, err
		}
	case doku.StatusFailed, doku.StatusExpired, doku.StatusTimeout:
		if o.Status != StatusPending {
			return o, nil
		}
		o.Status = StatusFailed
		if st.Status != doku.StatusFailed {
			o.Status = StatusExpired
		}
		o.UpdatedAt = now
		if fromNotification {
			o.NotificationPayload = st.Raw
		}
		if err := s.repo.Update(ctx, o); err != nil {
			return o, apperror.Internal(err)
		}
	}
	return o, nil
}

// earn records the affiliate commission of a paid order that used a voucher (a no-op for manual
// vouchers). A failure is logged and returned as 500; apply passes it on only to DOKU.
func (s *Service) earn(ctx context.Context, o Order, now time.Time) error {
	if s.affiliates == nil || o.VoucherID == "" {
		return nil
	}
	paidAt := now
	if o.PaidAt != nil {
		paidAt = *o.PaidAt
	}
	in := affiliate.EarnInput{OrderID: o.ID, VoucherID: o.VoucherID, Amount: o.Amount, PaidAt: paidAt}
	if err := s.affiliates.Earn(ctx, in); err != nil {
		s.log.Error("affiliate commission failed", "order_id", o.ID, "voucher_id", o.VoucherID, "err", err)
		return apperror.Internal(fmt.Errorf("affiliate commission for order %s: %w", o.ID, err))
	}
	return nil
}

// sendReceipt emails the buyer in the background: a slow or failing mail provider must not hold
// up (or fail) the DOKU notification or the customer's status check.
func (s *Service) sendReceipt(ctx context.Context, o Order, channel string, paidAt time.Time) {
	if s.receipts == nil {
		return
	}
	o.PaymentMethod, o.PaidAt = channel, &paidAt
	p := ToPaidOrder(o)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), receiptTimeout)
		defer cancel()
		if err := s.receipts.PaymentSucceeded(ctx, p); err != nil {
			s.log.Error("payment receipt email failed", "order_id", o.ID, "err", err)
		}
	}()
}

// ToPaidOrder is what the receipt email needs from a paid order.
func ToPaidOrder(o Order) notification.PaidOrder {
	p := notification.PaidOrder{
		OrderID: o.ID, InvoiceNumber: o.InvoiceNumber, UserID: o.UserID, SongID: o.SongID,
		Amount: o.Amount, NormalPrice: o.NormalPrice, SalePrice: o.SalePrice,
		VoucherCode: o.VoucherCode, VoucherDiscount: o.VoucherDiscount,
		PaymentMethod: o.PaymentMethod,
	}
	if o.PaidAt != nil {
		p.PaidAt = *o.PaidAt
	}
	return p
}

// PaidOrders finds a song's paid order for the admin "resend receipt" button (notification.PaidOrders).
type PaidOrders struct {
	Repo interface {
		LatestPaidForSong(ctx context.Context, songID string) (Order, error)
	}
}

// LatestPaid returns the song's latest paid order, or notification.ErrNoPaidOrder.
func (p PaidOrders) LatestPaid(ctx context.Context, songID string) (notification.PaidOrder, error) {
	o, err := p.Repo.LatestPaidForSong(ctx, songID)
	if errors.Is(err, ErrNotFound) {
		return notification.PaidOrder{}, notification.ErrNoPaidOrder
	}
	if err != nil {
		return notification.PaidOrder{}, err
	}
	return ToPaidOrder(o), nil
}

// fulfil unlocks the song and moves the buyer to customer (first purchase) or repeat_customer.
func (s *Service) fulfil(ctx context.Context, o Order, at time.Time) error {
	if err := s.songs.Unlock(ctx, o.SongID, o.UserID, at); err != nil {
		return apperror.Internal(fmt.Errorf("unlock song %s: %w", o.SongID, err))
	}
	if o.UserID == "" {
		return nil
	}
	paid, err := s.repo.CountPaid(ctx, o.UserID)
	if err != nil {
		return apperror.Internal(err)
	}
	t := user.TypeCustomer
	if paid >= 2 {
		t = user.TypeRepeatCustomer
	}
	if err := s.users.Promote(ctx, o.UserID, t); err != nil {
		return apperror.Internal(err)
	}
	return nil
}

func (s *Service) returnURL(songID, orderID string) string {
	base := strings.TrimRight(s.cfg.PublicBaseURL, "/")
	return base + "/songs/" + url.PathEscape(songID) + "?order=" + url.QueryEscape(orderID)
}

// newInvoice returns "LU-YYMMDD-XXXXXXXX" (18 chars: under DOKU's 30-char card limit, no symbols but "-").
func (s *Service) newInvoice(ctx context.Context, now time.Time) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for range 5 {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", fmt.Errorf("random invoice: %w", err)
		}
		for i := range b {
			b[i] = alphabet[int(b[i])%len(alphabet)]
		}
		inv := "LU-" + now.Format("060102") + "-" + string(b)
		taken, err := s.repo.InvoiceTaken(ctx, inv)
		if err != nil {
			return "", err
		}
		if !taken {
			return inv, nil
		}
	}
	return "", errors.New("could not mint a unique invoice number")
}

func displayName(u user.User) string {
	if u.Name != "" {
		return u.Name
	}
	name, _, _ := strings.Cut(u.Email, "@")
	return name
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}
