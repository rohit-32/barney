package api

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/oc-products/barney/internal/llm"
)

// modelChoice is the operator's explicit provider + model, stored in settings.
type modelChoice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

const modelSetting = "llm_model"

// savedModel reads the operator's choice, ignoring an empty value.
func (s *Server) savedModel(ctx context.Context) modelChoice {
	var choice modelChoice
	if err := s.Store.GetSetting(ctx, modelSetting, &choice); err != nil {
		return modelChoice{}
	}
	return choice
}

// defaultModel returns the model the operator picked for a provider, so a test
// or a write exercises exactly the model the agent will use.
func (s *Server) defaultModel(ctx context.Context, provider string) string {
	choice := s.savedModel(ctx)
	if choice.Provider == provider {
		return choice.Model
	}
	return ""
}

// providerKey resolves a key from the environment first, then the store.
func (s *Server) providerKey(ctx context.Context, provider string) string {
	return s.Store.EnvOrSecret(ctx, llm.KeyName(provider))
}

// handleModels lists the catalogue for one provider. It needs a key, because
// the selector should only offer models this install can actually call.
func (s *Server) handleModels(c *echo.Context) error {
	ctx := c.Request().Context()
	provider := llm.ProviderFor(c.QueryParam("provider"))
	if provider == "" {
		provider = "commandcode"
	}
	key := s.providerKey(ctx, provider)
	if key == "" {
		return bad(c, http.StatusBadRequest, llm.KeyName(provider)+" is not set")
	}
	models, err := llm.ListModels(ctx, provider, key, s.HTTP)
	if err != nil {
		return bad(c, http.StatusBadGateway, err.Error())
	}
	choice := s.savedModel(ctx)
	selected := ""
	if choice.Provider == provider {
		selected = choice.Model
	}
	return c.JSON(http.StatusOK, map[string]any{
		"provider": provider,
		"selected": selected,
		"default":  llm.DefaultModel(provider),
		"models":   models,
	})
}

// handleSetModel stores the provider + model. It refuses a model that is not in
// the catalogue so a typo cannot quietly disable the writer and the assistant.
func (s *Server) handleSetModel(c *echo.Context) error {
	var req struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	provider := llm.ProviderFor(llm.KeyName(req.Provider))
	if provider == "" {
		provider = req.Provider
	}
	if llm.KeyName(provider) == "" {
		return bad(c, http.StatusBadRequest, "unknown provider "+req.Provider)
	}
	if req.Model == "" {
		return bad(c, http.StatusBadRequest, "model required")
	}
	ctx := c.Request().Context()
	key := s.providerKey(ctx, provider)
	if key == "" {
		return bad(c, http.StatusBadRequest, llm.KeyName(provider)+" is not set")
	}
	models, err := llm.ListModels(ctx, provider, key, s.HTTP)
	if err != nil {
		return bad(c, http.StatusBadGateway, err.Error())
	}
	known := false
	for _, m := range models {
		if m.ID == req.Model {
			known = true
			break
		}
	}
	if !known {
		return bad(c, http.StatusBadRequest, req.Model+" is not offered by "+provider)
	}
	// Verify the model answers before saving, so a broken choice never becomes
	// the running configuration.
	client := llm.New(provider, key, req.Model, llm.BaseURL(provider), s.HTTP)
	if client == nil {
		return bad(c, http.StatusBadRequest, "could not build a "+provider+" client")
	}
	if _, err := client.Complete(ctx, "Reply with ok.", "ok"); err != nil {
		return bad(c, http.StatusBadGateway, err.Error())
	}
	if err := s.Store.SetSetting(ctx, modelSetting, modelChoice{Provider: provider, Model: req.Model}); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	if s.Model != nil {
		s.Model.Set(client)
	}
	s.ModelName = client.Name()
	s.Store.AddEvent(ctx, "integration", provider+" model: "+req.Model, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "provider": provider, "model": req.Model})
}
