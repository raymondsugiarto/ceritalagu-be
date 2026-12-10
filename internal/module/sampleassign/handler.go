package sampleassign

import (
	"github.com/gofiber/fiber/v3"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/admin"
	"github.com/yourorg/music-api/internal/response"
)

// AssignInput is the body of POST /admin/playground-songs/:id/assign.
type AssignInput struct {
	Email string `json:"email" validate:"required,email,max=254"`
}

// Handler serves the admin assignment endpoint.
type Handler struct {
	svc  *Service
	auth fiber.Handler
}

// NewHandler wires the service behind the admin guard.
func NewHandler(svc *Service, auth fiber.Handler) *Handler { return &Handler{svc: svc, auth: auth} }

// RegisterRoutes mounts the assignment route next to the playground routes.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	g := r.Group("/admin/playground-songs", h.auth)
	g.Post("/:id/assign", h.assign)
}

func (h *Handler) assign(c fiber.Ctx) error {
	id := c.Params("id")
	if id == "" {
		return apperror.NotFound("Sampel tidak ditemukan.")
	}
	var in AssignInput
	if err := c.Bind().Body(&in); err != nil {
		return err
	}
	out, err := h.svc.Assign(c.Context(), admin.FromCtx(c).ID, id, in.Email)
	if err != nil {
		return err
	}
	return response.OK(c, out)
}
