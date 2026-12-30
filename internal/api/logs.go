package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/logs"
)

// requestLogger records API calls, skipping successful polling and token
// refreshes so the log stays operator-readable.
func (s *Server) requestLogger() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			path := req.URL.Path
			if !strings.HasPrefix(path, "/api/v1/") {
				return next(c)
			}
			started := time.Now()
			err := next(c)
			_, status := echo.ResolveResponseStatus(c.Response(), err)
			skip := status < 400 && (path == "/api/v1/ui/state" || path == "/api/v1/auth/refresh")
			if skip || s.Log == nil {
				return err
			}
			route := c.Path()
			if route == "" {
				route = path
			}
			rid := req.Header.Get(echo.HeaderXRequestID)
			if rid == "" {
				rid = c.Response().Header().Get(echo.HeaderXRequestID)
			}
			actor, _ := c.Get("auth_sub").(string)
			msg := fmt.Sprintf("%s %s %d", req.Method, route, status)
			attrs := []any{
				"source", "http", "event", "http.request",
				"method", req.Method, "route", route, "status", status,
				"duration_ms", time.Since(started).Milliseconds(),
				"request_id", rid, "actor", actor, "remote_ip", c.RealIP(),
			}
			switch {
			case status >= 500:
				s.Log.Error(msg, attrs...)
			case status >= 400:
				s.Log.Warn(msg, attrs...)
			default:
				s.Log.Info(msg, attrs...)
			}
			return err
		}
	}
}

func parseLogFilter(c *echo.Context, limit int) (logs.Filter, error) {
	f := logs.Filter{Limit: limit}
	f.Level = strings.ToLower(strings.TrimSpace(c.QueryParam("level")))
	switch f.Level {
	case "", "debug", "info", "warn", "error":
	default:
		return f, fmt.Errorf("invalid level")
	}
	f.Source = strings.TrimSpace(c.QueryParam("source"))
	f.ProjectID = strings.TrimSpace(c.QueryParam("project"))
	f.Q = c.QueryParam("q")
	if raw := strings.TrimSpace(c.QueryParam("needs_you")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return f, fmt.Errorf("invalid needs_you")
		}
		f.NeedsYou = &b
	}
	for _, pair := range []struct {
		name string
		out  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		raw := strings.TrimSpace(c.QueryParam(pair.name))
		if raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, fmt.Errorf("invalid %s timestamp", pair.name)
		}
		*pair.out = t
	}
	if raw := strings.TrimSpace(c.QueryParam("before_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 0 {
			return f, fmt.Errorf("invalid before_id")
		}
		f.BeforeID = id
	}
	if raw := strings.TrimSpace(c.QueryParam("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return f, fmt.Errorf("invalid limit")
		}
		if n > 200 {
			n = 200
		}
		f.Limit = n
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	return f, nil
}

func (s *Server) handleLogs(c *echo.Context) error {
	if s.Logs == nil {
		return c.JSON(http.StatusOK, logs.Page{Rows: []logs.Row{}})
	}
	f, err := parseLogFilter(c, 100)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	page, err := s.Logs.Query(c.Request().Context(), f)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, page)
}

func (s *Server) handleLogsExport(c *echo.Context) error {
	if s.Logs == nil {
		return bad(c, http.StatusServiceUnavailable, "admin logs are not configured")
	}
	f, err := parseLogFilter(c, 500)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	f.BeforeID = 0
	f.Limit = 500
	ctx := c.Request().Context()
	page, err := s.Logs.Query(ctx, f)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	res := c.Response()
	res.Header().Set("Content-Type", "text/csv; charset=utf-8")
	res.Header().Set("Content-Disposition", `attachment; filename="barney-logs.csv"`)
	w := csv.NewWriter(res)
	_ = w.Write([]string{"id", "at", "level", "source", "event", "message", "project_id", "request_id", "actor", "duration_ms", "needs_you", "meta"})
	writeRows := func(rows []logs.Row) {
		for _, row := range rows {
			_ = w.Write([]string{
				strconv.FormatInt(row.ID, 10), row.At, row.Level, row.Source, row.Event, row.Message,
				row.ProjectID, row.RequestID, row.Actor, strconv.FormatInt(row.DurationMs, 10),
				strconv.FormatBool(row.NeedsYou), row.Meta,
			})
		}
	}
	writeRows(page.Rows)
	for page.NextBeforeID > 0 {
		f.BeforeID = page.NextBeforeID
		page, err = s.Logs.Query(ctx, f)
		if err != nil {
			if s.Log != nil {
				s.Log.Warn("log export page failed", "source", "api", "event", "logs.export", "error", err)
			}
			break
		}
		writeRows(page.Rows)
	}
	w.Flush()
	if err := w.Error(); err != nil && s.Log != nil {
		s.Log.Warn("log export write failed", "source", "api", "event", "logs.export", "error", err)
	}
	return nil
}
