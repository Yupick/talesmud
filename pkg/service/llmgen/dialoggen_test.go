package llmgen

import (
	"context"
	"strings"
	"testing"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dialogs"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/quests"
)

func TestDialogGeneratorDeterministicFallback(t *testing.T) {
	gen := NewDialogGenerator(New(nil, testRegistry(t), testConfig()), nil)

	res, err := gen.GenerateDialog(context.Background(), GenerateDialogRequest{
		NPCID:   "npc1",
		NPCName: "Edda",
		Theme:   "cripta",
		EligibleQuests: []CatalogRef{
			{ID: "q1", Name: "Ratas", Kind: "quest"},
		},
	})
	if err != nil {
		t.Fatalf("GenerateDialog: %v", err)
	}
	if res.Source != SourceDeterministic {
		t.Fatalf("source = %q, want deterministic", res.Source)
	}
	if res.Dialog == nil {
		t.Fatal("dialog is nil")
	}
	if res.Dialog.NodeID != "root" {
		t.Errorf("root nodeId = %q", res.Dialog.NodeID)
	}
	if !strings.Contains(res.Dialog.Text, "Edda") {
		t.Errorf("dialog text missing npc name: %q", res.Dialog.Text)
	}
	if !dialogHasExit(res.Dialog, map[*dialogs.Dialog]bool{}) {
		t.Error("deterministic dialog must have an exit")
	}
	// quest option should reference allowed quest
	found := false
	for _, opt := range res.Dialog.Options {
		if opt != nil && opt.QuestID == "q1" {
			found = true
		}
	}
	if !found {
		t.Error("expected quest-offer option for eligible quest")
	}
}

func TestDialogGeneratorAcceptsValidLLMJSON(t *testing.T) {
	payload := `{"name":"Charla","nodeId":"root","text":"Hola viajero.","options":[{"nodeId":"bye","text":"Adios","isDialogExit":true,"answer":{"nodeId":"bye_ans","text":"Vuelve pronto.","isDialogExit":true}}]}`
	client := &fakeClient{responses: []string{payload}, model: "test"}
	gen := NewDialogGenerator(New(client, testRegistry(t), testConfig()), nil)

	res, err := gen.GenerateDialog(context.Background(), GenerateDialogRequest{
		NPCID:      "npc1",
		NPCName:    "Edda",
		RequireLLM: true,
	})
	if err != nil {
		t.Fatalf("GenerateDialog: %v", err)
	}
	if res.Source != SourceLLM {
		t.Fatalf("source = %q, want llm", res.Source)
	}
	if res.Dialog.Name != "Charla" || res.Dialog.NodeID != "root" {
		t.Fatalf("unexpected dialog: %+v", res.Dialog)
	}
	if len(res.Dialog.Options) != 1 || res.Dialog.Options[0].Text != "Adios" {
		t.Fatalf("unexpected options: %+v", res.Dialog.Options)
	}
}

func TestDialogGeneratorRejectsUnknownQuestID(t *testing.T) {
	payload := `{"name":"Charla","nodeId":"root","text":"Hola.","options":[{"nodeId":"q","text":"Acepta","questId":"q-unknown","action":"accept","answer":{"nodeId":"qa","text":"Ok","isDialogExit":true}}]}`
	client := &fakeClient{responses: []string{payload, payload, payload}, model: "test"}
	gen := NewDialogGenerator(New(client, testRegistry(t), testConfig()), nil)

	_, err := gen.GenerateDialog(context.Background(), GenerateDialogRequest{
		NPCID:          "npc1",
		NPCName:        "Edda",
		RequireLLM:     true,
		EligibleQuests: []CatalogRef{{ID: "q1", Name: "Ratas"}},
	})
	if err == nil {
		t.Fatal("expected error for unknown questId")
	}
	if !strings.Contains(err.Error(), "eligible quest catalog") && !strings.Contains(err.Error(), "unknown_quest") {
		t.Fatalf("error = %v, want unknown quest", err)
	}
}

func TestDialogGeneratorNormalizesDefaults(t *testing.T) {
	payload := `{"name":"","nodeId":"","text":"Hola.","options":[{"nodeId":"","text":"Salir","isDialogExit":true,"answer":{"nodeId":"","text":"Hasta luego.","isDialogExit":true}}]}`
	client := &fakeClient{responses: []string{payload, payload}, model: "test"}
	gen := NewDialogGenerator(New(client, testRegistry(t), testConfig()), nil)

	res, err := gen.GenerateDialog(context.Background(), GenerateDialogRequest{
		NPCID:      "npc1",
		NPCName:    "Edda",
		RequireLLM: true,
	})
	if err != nil {
		t.Fatalf("GenerateDialog: %v", err)
	}
	if res.Dialog.NodeID != "root" {
		t.Errorf("root nodeId = %q, want root", res.Dialog.NodeID)
	}
	if res.Dialog.Name != "Dialogo de Edda" {
		t.Errorf("name = %q, want default", res.Dialog.Name)
	}
}

func TestEligibleQuestsForNPC(t *testing.T) {
	npcTemplate := &npc.NPCTemplate{Entity: &entities.Entity{ID: "npc1"}, Name: "Edda"}

	q1 := &quests.Quest{Entity: &entities.Entity{ID: "q1"}, Name: "Ratas", Description: "Mata ratas"}
	q1.Source.Type = "npc"
	q1.Source.NPCID = "npc1"
	q2 := &quests.Quest{Entity: &entities.Entity{ID: "q2"}, Name: "Otra"}
	q2.Source.Type = "npc"
	q2.Source.NPCID = "npc2"
	q3 := &quests.Quest{Entity: &entities.Entity{ID: "q3"}, Name: "Auto"}
	q3.Source.Type = "auto"
	q3.Source.NPCID = "npc1"

	refs := EligibleQuestsForNPC([]*quests.Quest{q1, q2, q3}, npcTemplate)
	if len(refs) != 1 || refs[0].ID != "q1" {
		t.Fatalf("refs = %+v, want only q1", refs)
	}
}
