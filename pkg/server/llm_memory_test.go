package server

import (
	"strings"
	"testing"

	"github.com/talesmud/talesmud/pkg/repository"
)

func TestFormatNPCMemoryLimitedRendersRecentTurnRing(t *testing.T) {
	mem := &repository.NPCMemory{
		NPCID:       "npc-elder",
		CharacterID: "char-1",
		Summary:     "Resumen antiguo.",
		Facts:       []string{"hecho viejo"},
		RecentTurns: []repository.NPCMemoryTurn{
			{Turn: 1, UserLine: "hola", NPCReply: "saludo 1"},
			{Turn: 2, UserLine: "pregunta", NPCReply: "respuesta 2"},
			{Turn: 3, UserLine: "segunda", NPCReply: "respuesta 3"},
			{Turn: 4, UserLine: "tercera", NPCReply: "respuesta 4"},
		},
	}

	out := formatNPCMemoryLimited(mem, 2)
	if !strings.Contains(out, "Jugador: tercera") || !strings.Contains(out, "NPC: respuesta 4") {
		t.Fatalf("effectiveTurns=2 should show the last two turns only, got %q", out)
	}
	if strings.Contains(out, "Jugador: hola") || strings.Contains(out, "Jugador: pregunta") {
		t.Fatalf("older turns should be sliced out, got %q", out)
	}
	if !strings.Contains(out, "Resumen antiguo.") || !strings.Contains(out, "hecho viejo") {
		t.Fatalf("summary and facts should remain, got %q", out)
	}

	empty := formatNPCMemoryLimited(nil, 2)
	if empty != "" {
		t.Fatalf("nil memory should render empty, got %q", empty)
	}
}
