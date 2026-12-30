package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/auth"
)

const refreshCookie = "barney_refresh"

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(c *echo.Context) error {
	if s.Auth == nil {
		return bad(c, http.StatusServiceUnavailable, "auth is not configured")
	}
	var req loginRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	username := strings.TrimSpace(req.Username)
	signed, err := s.Auth.Login(c.Request().Context(), username, req.Password, c.RealIP())
	switch {
	case errors.Is(err, auth.ErrRateLimited):
		s.Log.Warn("login rate limited", "source", "auth", "event", "auth.login.rate_limited", "actor", username, "remote_ip", c.RealIP())
		return bad(c, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.Log.Warn("login failed", "source", "auth", "event", "auth.login.failed", "actor", username, "remote_ip", c.RealIP())
		return bad(c, http.StatusUnauthorized, "invalid username or password")
	case err != nil:
		s.Log.Error("login error", "source", "auth", "event", "auth.login.error", "actor", username, "remote_ip", c.RealIP(), "error", err)
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Log.Info("login succeeded", "source", "auth", "event", "auth.login.ok", "actor", signed.Username, "remote_ip", c.RealIP())
	s.setRefreshCookie(c, signed.Refresh)
	return c.JSON(http.StatusOK, signed)
}

func (s *Server) handleRefresh(c *echo.Context) error {
	if s.Auth == nil {
		return bad(c, http.StatusServiceUnavailable, "auth is not configured")
	}
	cookie, err := c.Cookie(refreshCookie)
	if err != nil || cookie.Value == "" {
		return bad(c, http.StatusUnauthorized, "no refresh token")
	}
	signed, err := s.Auth.Refresh(c.Request().Context(), cookie.Value)
	if err != nil {
		s.Log.Warn("refresh failed", "source", "auth", "event", "auth.refresh.failed", "remote_ip", c.RealIP())
		s.clearRefreshCookie(c)
		return bad(c, http.StatusUnauthorized, "session expired")
	}
	s.setRefreshCookie(c, signed.Refresh)
	return c.JSON(http.StatusOK, signed)
}

func (s *Server) handleLogout(c *echo.Context) error {
	if s.Auth != nil {
		if cookie, err := c.Cookie(refreshCookie); err == nil {
			s.Auth.Logout(c.Request().Context(), cookie.Value)
		}
	}
	s.Log.Info("logout", "source", "auth", "event", "auth.logout", "remote_ip", c.RealIP())
	s.clearRefreshCookie(c)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{"username": s.Auth.Username})
}

// requireAuth rejects every admin call without a valid access token.
func (s *Server) requireAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		header := c.Request().Header.Get("Authorization")
		token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		if header == "" || token == "" || s.Auth == nil {
			s.Log.Warn("unauthorized request", "source", "auth", "event", "auth.unauthorized", "method", c.Request().Method, "route", c.Path(), "remote_ip", c.RealIP(), "reason", "missing token")
			return c.JSON(http.StatusUnauthorized, apiError{Error: "authentication required"})
		}
		claims, err := s.Auth.Verify(token)
		if err != nil {
			s.Log.Warn("unauthorized request", "source", "auth", "event", "auth.unauthorized", "method", c.Request().Method, "route", c.Path(), "remote_ip", c.RealIP(), "reason", "invalid token")
			return c.JSON(http.StatusUnauthorized, apiError{Error: "session expired"})
		}
		c.Set("auth_sub", claims.Sub)
		return next(c)
	}
}

func (s *Server) setRefreshCookie(c *echo.Context, value string) {
	c.SetCookie(&http.Cookie{
		Name:     refreshCookie,
		Value:    value,
		Path:     "/api/v1/auth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.requestIsHTTPS(c),
		MaxAge:   int(auth.RefreshTTL / time.Second),
	})
}

func (s *Server) clearRefreshCookie(c *echo.Context) {
	c.SetCookie(&http.Cookie{
		Name:     refreshCookie,
		Value:    "",
		Path:     "/api/v1/auth",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.requestIsHTTPS(c),
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

// requestIsHTTPS also honours a reverse proxy that terminates TLS.
func (s *Server) requestIsHTTPS(c *echo.Context) bool {
	if c.Request().TLS != nil {
		return true
	}
	return strings.EqualFold(c.Request().Header.Get("X-Forwarded-Proto"), "https")
}
