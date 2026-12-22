package web

import (
	"wokkibot/cookies"

	"github.com/gofiber/fiber/v2"
)

// Cookie values never leave the server: these handlers only return summaries.

func (h *AdminHandler) GetCookies(c *fiber.Ctx) error {
	services, err := cookies.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"services": services,
		"legacy":   cookies.LegacySummary(),
	})
}

func (h *AdminHandler) SaveCookies(c *fiber.Ctx) error {
	var body struct {
		Service string `json:"service"`
		Content string `json:"content"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	service, err := cookies.Save(body.Service, body.Content)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(service)
}

func (h *AdminHandler) DeleteCookies(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid ID"})
	}
	if err := cookies.Delete(int64(id)); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.SendStatus(fiber.StatusOK)
}
