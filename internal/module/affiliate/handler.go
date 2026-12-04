package affiliate

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/response"
)

const localsKey = "affiliate.current"

// Handler serves the affiliate account API (own sign-up, sign-in and session) and the admin
// affiliate API.
type Handler struct {
	svc    *Service
	admin  fiber.Handler
	actor  func(c fiber.Ctx) string
	secure bool
}

// NewHandler builds the handler. admin guards the admin routes; actor returns the admin ID for the
// audit log; secure sets the session cookie's Secure flag (true behind HTTPS).
func NewHandler(svc *Service, admin fiber.Handler, actor func(c fiber.Ctx) string, secure bool) *Handler {
	return &Handler{svc: svc, admin: admin, actor: actor, secure: secure}
}

// session requires a signed-in affiliate (affiliate_session cookie) and stores it for the handler.
func (h *Handler) session(c fiber.Ctx) error {
	a, err := h.svc.Authenticate(c.Context(), c.Cookies(SessionCookieName))
	if err != nil {
		return err
	}
	c.Locals(localsKey, a)
	return c.Next()
}

// current returns the affiliate set by session.
func current(c fiber.Ctx) Affiliate {
	a, _ := c.Locals(localsKey).(Affiliate)
	return a
}

func (h *Handler) program(c fiber.Ctx) error {
	st, err := h.svc.Settings(c.Context())
	if err != nil {
		return err
	}
	return response.OK(c, ProgramOutput{Enabled: st.Enabled, DefaultDiscountPercent: st.DefaultDiscountPercent,
		DefaultCommissionPercent: st.DefaultCommissionPercent})
}

func (h *Handler) signUp(c fiber.Ctx) error {
	var in SignUpInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.SignUp(c.Context(), in)
	if err != nil {
		return err
	}
	return response.Created(c, out)
}

func (h *Handler) signIn(c fiber.Ctx) error {
	var in SignInInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, token, err := h.svc.SignIn(c.Context(), in)
	if err != nil {
		return err
	}
	c.Cookie(sessionCookie(token, h.svc.signer.TTL(), h.secure))
	return response.OK(c, out)
}

func (h *Handler) signOut(c fiber.Ctx) error {
	c.Cookie(sessionCookie("", -time.Second, h.secure))
	return response.Message(c, "Kamu sudah keluar.")
}

func (h *Handler) me(c fiber.Ctx) error {
	out, err := h.svc.Me(c.Context(), current(c))
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) updateBank(c fiber.Ctx) error {
	var in UpdateBankInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.UpdateBank(c.Context(), current(c), in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) setPassword(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in SetPasswordInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	if err := h.svc.SetPassword(c.Context(), h.actor(c), id, in.Password); err != nil {
		return err
	}
	return response.Message(c, "Password afiliasi diganti.")
}

func (h *Handler) getSettings(c fiber.Ctx) error {
	out, err := h.svc.Settings(c.Context())
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) putSettings(c fiber.Ctx) error {
	var in SettingsInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.SaveSettings(c.Context(), h.actor(c), in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) list(c fiber.Ctx) error {
	out, err := h.svc.AdminList(c.Context(), Status(c.Query("status")))
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) get(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	out, err := h.svc.AdminGet(c.Context(), id)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) approve(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in ApproveInput
	if err := bindOptional(c, &in); err != nil {
		return err
	}
	out, err := h.svc.Approve(c.Context(), h.actor(c), id, in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) reject(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in NoteInput
	if err := bindOptional(c, &in); err != nil {
		return err
	}
	if err := h.svc.Reject(c.Context(), h.actor(c), id, in.Note); err != nil {
		return err
	}
	return response.Message(c, "Pengajuan afiliasi ditolak.")
}

func (h *Handler) suspend(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in NoteInput
	if err := bindOptional(c, &in); err != nil {
		return err
	}
	if err := h.svc.Suspend(c.Context(), h.actor(c), id, in.Note); err != nil {
		return err
	}
	return response.Message(c, "Afiliasi dinonaktifkan.")
}

func (h *Handler) payout(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in PayoutInput
	if err := bindOptional(c, &in); err != nil {
		return err
	}
	out, err := h.svc.Payout(c.Context(), h.actor(c), id, in)
	if err != nil {
		return err
	}
	return response.Created(c, out)
}

func (h *Handler) reveal(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	n, err := h.svc.RevealAccount(c.Context(), h.actor(c), id)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "no-store")
	return response.OK(c, RevealOutput{BankAccountNumber: n})
}

func (h *Handler) update(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in AdminUpdateInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.AdminUpdate(c.Context(), h.actor(c), id, in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) void(c fiber.Ctx) error {
	id, err := pathID(c)
	if err != nil {
		return err
	}
	var in VoidInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	if err := h.svc.VoidCommission(c.Context(), h.actor(c), id, in.Reason); err != nil {
		return err
	}
	return response.Message(c, "Komisi dibatalkan.")
}

// perIP limits a public route to limit requests per minute per client IP (like auth's).
func perIP(name string, limit int) fiber.Handler {
	return limiter.New(limiter.Config{
		Max:        limit,
		Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return "affiliate-" + name + ":" + c.IP()
		},
		LimitReached: func(_ fiber.Ctx) error {
			return apperror.TooMany("Terlalu banyak percobaan. Coba lagi sebentar lagi.").WithReason(apperror.ReasonTooManyAttempts)
		},
	})
}

// bindOptional binds the JSON body when there is one; an empty body leaves in untouched.
func bindOptional(c fiber.Ctx, in any) error {
	if len(c.Body()) == 0 {
		return nil
	}
	return c.Bind().Body(in)
}

func pathID(c fiber.Ctx) (string, error) {
	id := c.Params("id")
	if _, err := uuid.Parse(id); err != nil {
		return "", apperror.BadRequest("ID tidak valid.")
	}
	return id, nil
}
