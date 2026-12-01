package affiliate

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/auth"
	"github.com/yourorg/music-api/internal/module/user"
	"github.com/yourorg/music-api/internal/response"
)

// Authenticator turns the customer session token into the signed-in user (auth.Service).
type Authenticator interface {
	Authenticate(ctx context.Context, token string) (user.User, error)
}

// Handler serves the customer affiliate API and the admin affiliate API.
type Handler struct {
	svc   *Service
	auth  Authenticator
	admin fiber.Handler
	actor func(c fiber.Ctx) string
}

// NewHandler builds the handler. auth signs in customers; admin guards the admin routes; actor
// returns the admin ID for the audit log.
func NewHandler(svc *Service, auth Authenticator, admin fiber.Handler, actor func(c fiber.Ctx) string) *Handler {
	return &Handler{svc: svc, auth: auth, admin: admin, actor: actor}
}

// compile-time check: the real auth service is what serve.go passes.
var _ Authenticator = (*auth.Service)(nil)

// customer returns the signed-in user, or the 401 login_required error.
func (h *Handler) customer(c fiber.Ctx) (user.User, error) {
	return h.auth.Authenticate(c.Context(), c.Cookies(auth.CookieName))
}

func (h *Handler) program(c fiber.Ctx) error {
	st, err := h.svc.Settings(c.Context())
	if err != nil {
		return err
	}
	return response.OK(c, ProgramOutput{Enabled: st.Enabled, DefaultDiscountAmount: st.DefaultDiscountAmount,
		DefaultCommissionPercent: st.DefaultCommissionPercent})
}

func (h *Handler) me(c fiber.Ctx) error {
	u, err := h.customer(c)
	if err != nil {
		return err
	}
	out, err := h.svc.Me(c.Context(), u)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) register(c fiber.Ctx) error {
	u, err := h.customer(c)
	if err != nil {
		return err
	}
	var in RegisterInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.Register(c.Context(), u, in)
	if err != nil {
		return err
	}
	return response.Created(c, out)
}

func (h *Handler) updateBank(c fiber.Ctx) error {
	u, err := h.customer(c)
	if err != nil {
		return err
	}
	var in UpdateBankInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.UpdateBank(c.Context(), u, in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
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
