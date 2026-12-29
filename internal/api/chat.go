package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/store"
)

type chatRequest struct {
	Message string `json:"message"`
	View    string `json:"view"`
}

func (s *Server) handleChat(c *echo.Context) error {
	if s.Assistant == nil || !s.Assistant.Enabled() {
		return bad(c, http.StatusServiceUnavailable, "chat needs a tool-capable model key (Anthropic, OpenAI or CommandCode) in Settings")
	}
	var req chatRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	reply, err := s.Assistant.Ask(c.Request().Context(), req.Message, req.View)
	if err != nil {
		return bad(c, http.StatusBadGateway, err.Error())
	}
	return c.JSON(http.StatusOK, reply)
}

func (s *Server) handleChatThread(c *echo.Context) error {
	thread, err := s.Store.ChatThread(c.Request().Context(), 80)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"messages": thread})
}

func (s *Server) handleChatClear(c *echo.Context) error {
	if err := s.Store.ClearChat(c.Request().Context()); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// handleChatUndo restores one snapshot taken before an assistant write.
func (s *Server) handleChatUndo(c *echo.Context) error {
	ctx := c.Request().Context()
	undo, err := s.Store.UndoByID(ctx, c.Param("id"))
	if err != nil {
		return bad(c, http.StatusNotFound, "nothing to undo")
	}
	if err := s.applyUndo(ctx, undo); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	_ = s.Store.DeleteUndo(ctx, undo.ID)
	s.Store.AddEvent(ctx, "undo", "assistant change reverted on "+undo.Target, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) applyUndo(ctx context.Context, undo store.Undo) error {
	switch undo.Target {
	case "icp", "offers", "sending", "signals", "product", "agent_prompt", "setup":
		return s.Svc.RestoreSetting(ctx, undo.Key, undo.BeforeJSON)
	case "project":
		var project store.Project
		if err := json.Unmarshal([]byte(undo.BeforeJSON), &project); err != nil {
			return err
		}
		_, err := s.Store.UpdateProject(ctx, project.ID, project.Name, project.Description)
		return err
	case "template":
		var tpl store.Template
		if err := json.Unmarshal([]byte(undo.BeforeJSON), &tpl); err != nil {
			return err
		}
		return s.Svc.RestoreTemplate(ctx, tpl.ID, tpl.Name, tpl.Offer, tpl.Steps)
	default:
		return errors.New("cannot undo " + undo.Target)
	}
}
