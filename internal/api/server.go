package api

import (
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/oc-products/barney/web"
)

// New builds the HTTP surface. The dashboard and the progress tracker are
// embedded, so the binary has no asset directory dependency.
func New(log *slog.Logger) *echo.Echo {
	e := echo.New()
	e.Use(
		middleware.Recover(),
		middleware.RequestID(),
		middleware.RequestLogger(),
		middleware.BodyLimit(2<<20),
	)

	e.GET("/healthz", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, map[string]any{"ok": true, "service": "barney"})
	})

	e.GET("/tracker.html", func(c *echo.Context) error {
		return c.Blob(http.StatusOK, "text/html; charset=utf-8", web.Tracker)
	})

	e.GET("/flow.html", func(c *echo.Context) error {
		return c.Blob(http.StatusOK, "text/html; charset=utf-8", web.Flow)
	})

	e.GET("/", func(c *echo.Context) error {
		return c.Blob(http.StatusOK, "text/html; charset=utf-8", web.Index)
	})

	log.Debug("http surface ready")
	return e
}
