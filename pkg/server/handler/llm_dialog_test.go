package handler

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/service/llmgen"
	"github.com/talesmud/talesmud/pkg/service/llmprompt"
)

func newTestDialogGenHandler(t *testing.T) (*LLMHandler, *gin.Engine, string) {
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
	pipeline := llmgen.New(nil, reg, cfg)

	svc := facade.NPCTemplatesService()
	tpl := &npc.NPCTemplate{Name: "Edda", Role: "quest_giver", Level: 3, MaxHp: 30, CreatureType: "humanoid", CombatStyle: "melee", Difficulty: "normal"}
	created, err := svc.Create(tpl)
	if err != nil {
		t.Fatalf("create npc: %v", err)
	}

	h := &LLMHandler{
		Pipeline:      pipeline,
		DialogGen:     llmgen.NewDialogGenerator(pipeline, nil),
		QuestsService: facade.QuestsService(),
		NPCService:    svc,
	}
	return h, gin.New(), created.ID
}

func TestGenerateDialogDryRun(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _, npcID := newTestDialogGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/dialogs/generate", gin.H{
		"npcId": npcID,
		"goal":  "dar la bienvenida",
		"theme": "taberna",
	}, nil, nil, h.GenerateDialog)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Dialog   map[string]any `json:"dialog"`
		Issues   []any          `json:"issues"`
		DryRun   bool           `json:"dryRun"`
		Source   string         `json:"source"`
		Attempts int            `json:"attempts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.DryRun {
		t.Fatal("expected dryRun true")
	}
	if body.Source != string(llmgen.SourceDeterministic) {
		t.Fatalf("source=%q want deterministic", body.Source)
	}
	if body.Dialog == nil || body.Dialog["text"] == "" {
		t.Fatalf("missing dialog: %+v", body.Dialog)
	}
	if body.Issues == nil {
		t.Fatal("issues should be present (possibly empty)")
	}
}

func TestGenerateDialogUnknownNPC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _, _ := newTestDialogGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/dialogs/generate", gin.H{
		"npcId": "missing",
	}, nil, nil, h.GenerateDialog)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGenerateDialogMissingNPCID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _, _ := newTestDialogGenHandler(t)

	rec := performHandlerRequest(http.MethodPost, "/api/creator/llm/dialogs/generate", gin.H{}, nil, nil, h.GenerateDialog)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}
