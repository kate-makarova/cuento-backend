package MCP

import (
	"context"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"net/http"

	"cuento-backend/src/Logging"
	"github.com/mark3labs/mcp-go/server"
	"google.golang.org/genai"
)

// getActivePool returns the model pool of the site that owns db, or nil if AI is not set up.
func getActivePool(db *sql.DB) ModelPool {
	ai := aiFor(db)
	ai.poolMu.RLock()
	defer ai.poolMu.RUnlock()
	return ai.pool
}

// SwitchPool replaces the site's model pool without restarting the server.
func SwitchPool(db *sql.DB, pool ModelPool) {
	ai := aiFor(db)
	ai.poolMu.Lock()
	defer ai.poolMu.Unlock()
	ai.pool = pool
	Logging.Infof("", "MCP: switched to pool %T", pool)
}

// InitPoolFromSettings reads model_pool_source and related settings from the DB
// and activates the appropriate pool. Called on startup and after settings change.
func InitPoolFromSettings(db *sql.DB) {
	source, _ := Services.GetGlobalSetting("model_pool_source", db)
	switch source {
	case "openrouter":
		apiKey, _ := Services.GetGlobalSetting("openrouter_api_key", db)
		freeOnly, _ := Services.GetGlobalSetting("openrouter_use_free_only", db)
		SwitchPool(db, NewOpenRouterModelPool(apiKey, freeOnly != "n"))
	case "groq":
		apiKey, _ := Services.GetGlobalSetting("groq_api_key", db)
		SwitchPool(db, NewGroqModelPool(apiKey))
	default:
		SwitchPool(db, NewAIModelPool(db))
	}
}

func ReinitializeAgent(db *sql.DB) {
	InitPoolFromSettings(db)
}

// StartSiteAI loads the site's model pool and starts its AI task queue worker.
func StartSiteAI(db *sql.DB) {
	InitPoolFromSettings(db)
	StartQueueWorker(db)
}

// StartMCPServer serves the AI tools over MCP. Each request runs against the site it is for.
func StartMCPServer(addr string) error {
	s := server.NewMCPServer(
		"cuento",
		"1.0.0",
		server.WithToolCapabilities(true),
	)

	registerLoreTools(s)
	registerSearchTools(s)
	registerCitationTools(s)

	httpServer := server.NewStreamableHTTPServer(s,
		server.WithHTTPContextFunc(func(ctx context.Context, r *http.Request) context.Context {
			return Services.WithSite(ctx, Services.ResolveSite(r))
		}),
	)
	Logging.Infof("", "MCP server listening on %s/mcp", addr)
	return httpServer.Start(addr)
}

func ListAvailableModels(db *sql.DB) ([]string, error) {
	apiKey, err := Services.GetGlobalSetting("ai_api_key", db)
	if err != nil || apiKey == "" {
		return []string{}, nil
	}

	aiName, err := Services.GetGlobalSetting("ai_name", db)
	if err != nil || aiName == "" {
		return []string{}, nil
	}

	switch aiName {
	case "gemini":
		client, err := genai.NewClient(context.Background(), &genai.ClientConfig{APIKey: apiKey})
		if err != nil {
			return nil, fmt.Errorf("failed to create Gemini client: %w", err)
		}
		page, err := client.Models.List(context.Background(), nil)
		if err != nil {
			return nil, fmt.Errorf("failed to list Gemini models: %w", err)
		}
		names := make([]string, 0, len(page.Items))
		for _, m := range page.Items {
			names = append(names, m.Name)
		}
		return names, nil
	default:
		return []string{}, nil
	}
}
