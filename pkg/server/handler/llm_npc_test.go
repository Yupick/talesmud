package handler

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/talesmud/talesmud/pkg/service/llmgen"
	"github.com/talesmud/talesmud/pkg/service/llmprompt"
)

func newTestNPCGenHandler(t *testing.T) (*LLMHandler, *gin.Engine) {
	t.Helper()
	reg, err := llmprompt.NewRegistry("")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	cfg := llmgen.ConfigFromEnv()
	cfg.AllowDeterministic = true
	cfg.Cache = llmgen.NewCache(8)
	cfg.CacheTTL = map[llmgen.Task]time.Duration{}
	cfg.Limiter = llmgen.NewWindowLimiter(1000, time.Hour)
	facade := testFacade(t)
	return &LLMHandler{
		Pipeline:   llmgen.New(nil, reg, cfg),
		NPCGen:     llmgen.NewNPCGenerator(llmgen.New(nil, reg, cfg)),
		NPCService: facade.NPCTemplatesService(),
	}, gin.New()
}

func TestGenerateNPCDryRun(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newTestNPCGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/npcs/generate", gin.H{
		"role":   "enemy",
		"level":  4,
		"zoneId": "Cripta",
	}, nil, nil, h.GenerateNPC)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		NPC    map[string]any `json:"npc"`
		DryRun bool           `json:"dryRun"`
		Source string         `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if !body.DryRun || body.Source != string(llmgen.SourceDeterministic) {
		t.Fatalf("unexpected meta: dryRun=%v source=%q", body.DryRun, body.Source)
	}
	if body.NPC["role"] != "enemy" || body.NPC["level"] != float64(4) {
		t.Fatalf("unexpected npc: %v", body.NPC)
	}
	if body.NPC["id"] != nil {
		t.Fatalf("dry run must not persist an id: %v", body.NPC["id"])
	}
}

func TestGenerateNPCCommitStoresTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newTestNPCGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/npcs/generate", gin.H{
		"role":   "guard",
		"level":  6,
		"zoneId": "Puerta Norte",
		"commit": true,
	}, nil, nil, h.GenerateNPC)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		NPC    map[string]any `json:"npc"`
		DryRun bool           `json:"dryRun"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.DryRun {
		t.Fatal("commit response must not be a dry run")
	}
	if id, _ := body.NPC["id"].(string); id == "" {
		t.Fatalf("committed npc has no id: %v", body.NPC)
	}
}

func TestGenerateNPCValidationError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := newTestNPCGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/npcs/generate", gin.H{
		"role":  "enemy",
		"level": 500,
	}, nil, nil, h.GenerateNPC)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}
