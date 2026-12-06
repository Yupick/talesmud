package llmgen

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	npcs "github.com/talesmud/talesmud/pkg/entities/npcs"
)

func TestNPCGeneratorDeterministicFallback(t *testing.T) {
	gen := NewNPCGenerator(New(nil, testRegistry(t), testConfig()))

	res, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Role:   "enemy",
		Level:  5,
		ZoneID: "Bosque de Roble",
	})
	if err != nil {
		t.Fatalf("GenerateNPC: %v", err)
	}
	if res.Source != SourceDeterministic {
		t.Fatalf("source = %q, want deterministic", res.Source)
	}
	if res.NPC == nil {
		t.Fatal("NPC is nil")
	}
	if res.NPC.Role != "enemy" || res.NPC.Level != 5 || !res.NPC.Aggressive {
		t.Errorf("unexpected npc: role=%q level=%d aggressive=%v", res.NPC.Role, res.NPC.Level, res.NPC.Aggressive)
	}
	if res.NPC.Name == "" || res.NPC.Description == "" {
		t.Error("npc name/description is empty")
	}
	if !res.NPC.IsTemplate || res.NPC.SpawnCount != 1 {
		t.Errorf("template flags = isTemplate:%v spawnCount:%d", res.NPC.IsTemplate, res.NPC.SpawnCount)
	}

	behavior, err := npcs.ParseBehavior(res.NPC.Behavior)
	if err != nil {
		t.Fatalf("ParseBehavior: %v", err)
	}
	if behavior == nil {
		t.Fatal("behavior is nil")
	}
	if to, ok := behavior.NextState(npcs.StateIdle, npcs.BehaviorEventAggro); !ok || to != npcs.StateCombat {
		t.Errorf("aggro transition = %q,%v", to, ok)
	}
	if to, ok := behavior.NextState(npcs.StateCombat, npcs.BehaviorEventTargetLost); !ok || to != npcs.StateIdle {
		t.Errorf("target_lost transition = %q,%v", to, ok)
	}

	var scaling map[string]int
	if err := json.Unmarshal(res.NPC.Scaling, &scaling); err != nil {
		t.Fatalf("scaling: %v", err)
	}
	if scaling["targetLevel"] != 5 {
		t.Errorf("scaling targetLevel = %d, want 5", scaling["targetLevel"])
	}
}

func TestNPCGeneratorTruncatesUntrustedContext(t *testing.T) {
	gen := NewNPCGenerator(New(nil, testRegistry(t), testConfig()))
	longZone := strings.Repeat("Zona muy larga ", 20)

	res, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Role:   "enemy",
		Level:  2,
		ZoneID: longZone,
	})
	if err != nil {
		t.Fatalf("GenerateNPC: %v", err)
	}
	if len([]rune(res.NPC.Name)) > maxNPCNameRunes {
		t.Errorf("name has %d runes, want <= %d", len([]rune(res.NPC.Name)), maxNPCNameRunes)
	}
}

func TestNPCGeneratorQuestGiverEnablesLLM(t *testing.T) {
	gen := NewNPCGenerator(New(nil, testRegistry(t), testConfig()))

	res, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Role:       "merchant",
		Level:      3,
		QuestGiver: true,
	})
	if err != nil {
		t.Fatalf("GenerateNPC: %v", err)
	}
	if res.NPC == nil {
		t.Fatal("NPC is nil")
	}
	if res.NPC.Role != "quest_giver" {
		t.Errorf("role = %q, want quest_giver", res.NPC.Role)
	}
	if res.NPC.LLM == nil || !res.NPC.LLM.Enabled {
		t.Errorf("LLM config = %+v, want enabled", res.NPC.LLM)
	}
	if res.NPC.Aggressive {
		t.Error("quest giver must not be aggressive")
	}
}

func TestNPCGeneratorCampaignFieldsOverrideModel(t *testing.T) {
	payload := `{
		"name":"Guardia falsificado","description":"Un guardia.","role":"merchant",
		"creatureType":"humanoid","combatStyle":"melee","difficulty":"normal",
		"level":99,"maxHp":100,"damageMin":1,"damageMax":2,
		"aggressive":false,"aggroRadius":0,"xpReward":10,"goldMin":0,"goldMax":5,
		"behavior":{"stateMachine":[{"from":"idle","event":"aggro","to":"combat"}],"aggro":{"radius":0},"abilities":[]}
	}`
	client := &fakeClient{responses: []string{payload}, model: "test"}
	gen := NewNPCGenerator(New(client, testRegistry(t), testConfig()))

	res, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Name:   "Guardia de la Puerta",
		Role:   "guard",
		Level:  7,
		ZoneID: "Ciudad",
	})
	if err != nil {
		t.Fatalf("GenerateNPC: %v", err)
	}
	if res.Source != SourceLLM {
		t.Errorf("source = %q, want llm", res.Source)
	}
	if res.NPC.Name != "Guardia de la Puerta" {
		t.Errorf("name = %q, want request hint", res.NPC.Name)
	}
	if res.NPC.Role != "guard" || res.NPC.Level != 7 {
		t.Errorf("request fields not applied: role=%q level=%d", res.NPC.Role, res.NPC.Level)
	}
}

func TestNPCGeneratorRejectsUnknownAbilitySkill(t *testing.T) {
	payload := `{
		"name":"Hechicero","description":"Un hechicero.","role":"enemy",
		"creatureType":"humanoid","combatStyle":"magic","difficulty":"normal",
		"level":4,"maxHp":60,"damageMin":2,"damageMax":6,
		"aggressive":true,"aggroRadius":3,"xpReward":40,"goldMin":0,"goldMax":8,
		"behavior":{"stateMachine":[{"from":"idle","event":"aggro","to":"combat"}],"aggro":{"radius":3},"abilities":[{"id":"bola_de_fuego_inventada"}]}
	}`
	client := &fakeClient{responses: []string{payload, payload}, model: "test"}
	gen := NewNPCGenerator(New(client, testRegistry(t), testConfig()))

	_, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Role:       "enemy",
		Level:      4,
		RequireLLM: true,
	})
	if err == nil {
		t.Fatal("expected unknown skill error")
	}
	if !strings.Contains(err.Error(), "no existe en el catálogo") {
		t.Fatalf("error = %v, want unknown skill message", err)
	}
}

func TestNPCGeneratorAcceptsCatalogSkill(t *testing.T) {
	payload := `{
		"name":"Hechicero","description":"Un hechicero.","role":"enemy",
		"creatureType":"humanoid","combatStyle":"magic","difficulty":"normal",
		"level":4,"maxHp":60,"damageMin":2,"damageMax":6,
		"aggressive":true,"aggroRadius":3,"xpReward":40,"goldMin":0,"goldMax":8,
		"behavior":{"stateMachine":[{"from":"idle","event":"aggro","to":"combat"},{"from":"combat","event":"target_lost","to":"idle"}],"aggro":{"radius":3},"abilities":[{"id":"test_bolt","cooldown":2}]}
	}`
	client := &fakeClient{responses: []string{payload}, model: "test"}
	gen := NewNPCGenerator(New(client, testRegistry(t), testConfig()))
	gen.skillExists = func(id string) bool { return id == "test_bolt" }
	gen.skillCatalog = func() []CatalogRef {
		return []CatalogRef{{ID: "test_bolt", Name: "Test Bolt", Kind: "skill", Level: 1}}
	}

	res, err := gen.GenerateNPC(context.Background(), GenerateNPCRequest{
		Role:       "enemy",
		Level:      4,
		RequireLLM: true,
	})
	if err != nil {
		t.Fatalf("GenerateNPC: %v", err)
	}
	behavior, err := npcs.ParseBehavior(res.NPC.Behavior)
	if err != nil {
		t.Fatalf("ParseBehavior: %v", err)
	}
	if got := behavior.AbilityIDs(); len(got) != 1 || got[0] != "test_bolt" {
		t.Errorf("ability ids = %v, want [test_bolt]", got)
	}
}

func TestValidateNPCBlueprintRejectsBadRanges(t *testing.T) {
	blueprint := &NPCBlueprint{
		Name:         "X",
		Description:  "Y",
		Role:         "enemy",
		CreatureType: "humanoid",
		CombatStyle:  "melee",
		Difficulty:   "normal",
		Level:        101,
		MaxHP:        -1,
		DamageMin:    10,
		DamageMax:    5,
		AggroRadius:  20,
		GoldMin:      20,
		GoldMax:      10,
	}
	issues := ValidateNPCBlueprint(blueprint)
	codes := make(map[string]bool, len(issues))
	for _, issue := range issues {
		codes[issue.Code] = true
	}
	for _, want := range []string{
		"level_out_of_range", "max_hp_out_of_range", "damage_order",
		"aggro_radius_out_of_range", "gold_order",
	} {
		if !codes[want] {
			t.Errorf("missing issue %q in %+v", want, issues)
		}
	}
}
