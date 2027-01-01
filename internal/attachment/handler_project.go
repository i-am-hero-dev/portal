// Package attachment — handler_project.go: the project page's file panel.
package attachment

import (
	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// projectOID checks the project for the caller and returns its id.
func (h *Handler) projectOID(c fiber.Ctx) (bson.ObjectID, error) {
	id := c.Params("id")
	if err := h.projectCheck(c.Context(), id); err != nil {
		return bson.ObjectID{}, err
	}
	return bson.ObjectIDFromHex(id)
}

func (h *Handler) renderProject(c fiber.Ctx, projectID bson.ObjectID) error {
	items, err := h.svc.ListForProject(c.Context(), projectID)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Panel(PanelView{Title: "Project files", BaseURL: "/projects/" + projectID.Hex() + "/attachments", Direct: h.svc.SupportsDirectUploads()}, items).Render(c.Context(), c)
}

func (h *Handler) projectPanel(c fiber.Ctx) error {
	oid, err := h.projectOID(c)
	if err != nil {
		return err
	}
	return h.renderProject(c, oid)
}

func (h *Handler) projectUpload(c fiber.Ctx) error {
	oid, err := h.projectOID(c)
	if err != nil {
		return err
	}
	err = eachUpload(c, func(name string, data []byte) error {
		_, aerr := h.svc.AddToProject(c.Context(), oid, name, data)
		return aerr
	})
	if err != nil {
		return err
	}
	return h.renderProject(c, oid)
}
