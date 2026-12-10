package gift

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/limiter"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/response"
)

const userLocalsKey = "gift.user_id"

// Handler serves the buyer's gift API and the recipient's open, lyrics and audio routes.
type Handler struct {
	svc      *Service
	customer fiber.Handler
	secure   bool
}

// NewHandler builds the handler. customer guards the buyer routes (see CustomerGuard); secure sets the
// recipient cookie's Secure flag.
func NewHandler(svc *Service, customer fiber.Handler, secure bool) *Handler {
	return &Handler{svc: svc, customer: customer, secure: secure}
}

// CustomerGuard requires a signed-in customer. userIDFromCookie checks the value of the customer session
// cookie (cookieName) and returns the user's ID. The ID is stored for the handlers.
func CustomerGuard(cookieName string, userIDFromCookie func(ctx context.Context, cookie string) (string, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		id, err := userIDFromCookie(c.Context(), c.Cookies(cookieName))
		if err != nil || id == "" {
			return apperror.Unauthorized("Silakan masuk terlebih dahulu.")
		}
		c.Locals(userLocalsKey, id)
		return c.Next()
	}
}

func userID(c fiber.Ctx) string {
	id, _ := c.Locals(userLocalsKey).(string)
	return id
}

func (h *Handler) list(c fiber.Ctx) error {
	out, err := h.svc.List(c.Context(), userID(c))
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) create(c fiber.Ctx) error {
	out, err := h.svc.Create(c.Context(), userID(c), c.Params("id"))
	if err != nil {
		return err
	}
	return response.Created(c, out)
}

func (h *Handler) setPassCode(c fiber.Ctx) error {
	var in PassCodeInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.SetPassCode(c.Context(), userID(c), c.Params("id"), in.PassCode, in.AnimationCode)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *Handler) revoke(c fiber.Ctx) error {
	out, err := h.svc.Revoke(c.Context(), userID(c), c.Params("id"))
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

// open checks the pass code and, when right, sets the recipient cookie for this gift only.
func (h *Handler) open(c fiber.Ctx) error {
	var in PassCodeInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	token := c.Params("token")
	access, err := h.svc.Open(c.Context(), token, in.PassCode)
	if err != nil {
		return err
	}
	c.Cookie(h.accessCookie(token, access))
	return response.OK(c, fiber.Map{"opened": true})
}

// song returns the gifted song's lyrics and metadata to the recipient.
func (h *Handler) song(c fiber.Ctx) error {
	g, err := h.recipient(c)
	if err != nil {
		return err
	}
	out, err := h.svc.Song(c.Context(), g)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

// audio streams the full song to the recipient. ?download=1 saves it as a file.
func (h *Handler) audio(c fiber.Ctx) error {
	g, err := h.recipient(c)
	if err != nil {
		return err
	}
	data, title, err := h.svc.Audio(c.Context(), g)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, "audio/mpeg")
	c.Set(fiber.HeaderCacheControl, "private, max-age=3600")
	if c.Query("download") != "" {
		c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+downloadName(title)+`.mp3"`)
	}
	return c.Send(data)
}

// recipient checks the gift_access cookie for the gift in the URL.
func (h *Handler) recipient(c fiber.Ctx) (Gift, error) {
	return h.svc.Authenticate(c.Context(), c.Params("token"), c.Cookies(CookieName))
}

func (h *Handler) accessCookie(token, value string) *fiber.Cookie {
	return &fiber.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     CookiePath(token),
		MaxAge:   int(AccessTTL.Seconds()),
		HTTPOnly: true,
		Secure:   h.secure,
		SameSite: fiber.CookieSameSiteLaxMode,
	}
}

// downloadName keeps letters, digits, spaces and dashes of the title, the same as the song module.
func downloadName(title string) string {
	var b strings.Builder
	for _, r := range title {
		if r == ' ' || r == '-' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "lagu"
	}
	return b.String()
}

// perIP limits requests per client IP, like the auth and affiliate limiters.
func perIP(name string, limit int) fiber.Handler {
	return limiter.New(limiter.Config{
		Max:        limit,
		Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return "gift-" + name + ":" + c.IP()
		},
		LimitReached: func(_ fiber.Ctx) error {
			return apperror.TooMany("Terlalu banyak percobaan. Coba lagi sebentar lagi.").WithReason(apperror.ReasonTooManyAttempts)
		},
	})
}

// animations lists the animations a buyer can choose (public).
func (h *Handler) animations(c fiber.Ctx) error {
	out, err := h.svc.ListAnimations(c.Context())
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

// AnimationAdminHandler serves the admin master list of gift animations.
type AnimationAdminHandler struct {
	svc  *Service
	auth fiber.Handler
}

// NewAnimationAdminHandler wires the admin routes behind the admin guard.
func NewAnimationAdminHandler(svc *Service, auth fiber.Handler) *AnimationAdminHandler {
	return &AnimationAdminHandler{svc: svc, auth: auth}
}

// RegisterRoutes mounts the admin routes.
func (h *AnimationAdminHandler) RegisterRoutes(r fiber.Router) {
	g := r.Group("/admin/gift-animations", h.auth)
	g.Get("/", h.list)
	g.Patch("/:id", h.update)
}

func (h *AnimationAdminHandler) list(c fiber.Ctx) error {
	out, err := h.svc.AdminListAnimations(c.Context())
	if err != nil {
		return err
	}
	return response.OK(c, out)
}

func (h *AnimationAdminHandler) update(c fiber.Ctx) error {
	var in AnimationUpdateInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.AdminUpdateAnimation(c.Context(), c.Params("id"), in)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}
