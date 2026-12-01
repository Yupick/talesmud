package game

import (
	"testing"

	"github.com/talesmud/talesmud/pkg/entities"
	"github.com/talesmud/talesmud/pkg/entities/dialogs"
)

func TestAuthoredNPCDialogueFallbackRendersRootNode(t *testing.T) {
	root := &dialogs.Dialog{
		Entity: &entities.Entity{ID: "dialog-fallback"},
		NodeID: "main",
		Text:   "  El guardia   sonríe.  ",
		Options: []*dialogs.Dialog{
			{Entity: &entities.Entity{ID: "opt-1"}, NodeID: "walls", Text: "Preguntar por los muros"},
			nil,
			{Entity: &entities.Entity{ID: "opt-2"}, NodeID: "bye", Text: "Despedirse"},
		},
	}

	text, options := authoredNPCDialogueFallbackFromDialog(root)
	if text != "El guardia sonríe." {
		t.Fatalf("fallback text = %q", text)
	}
	if len(options) != 2 {
		t.Fatalf("fallback options = %d, want 2", len(options))
	}
	if options[0].Label != "Preguntar por los muros" || options[0].NodeID != "walls" || options[0].Kind != "flavor" {
		t.Fatalf("unexpected first option: %+v", options[0])
	}
	if options[1].Label != "Despedirse" || options[1].NodeID != "bye" {
		t.Fatalf("unexpected second option: %+v", options[1])
	}
}

func TestMatchAuthoredDialogLabelFindsNodeAndOption(t *testing.T) {
	root := &dialogs.Dialog{
		Entity: &entities.Entity{ID: "dialog-1"},
		NodeID: "main",
		Text:   "Bienvenido, viajero.",
		Options: []*dialogs.Dialog{
			{
				Entity: &entities.Entity{ID: "option-1"},
				NodeID: "walls",
				Text:   "Preguntar por los muros",
			},
			{
				Entity: &entities.Entity{ID: "option-2"},
				NodeID: "bye",
				Text:   "Despedirse",
			},
		},
	}

	if got := matchAuthoredDialogLabel(root, "¿Preguntar por los muros?"); got != "walls" {
		t.Fatalf("option label matched %q, want walls", got)
	}
	if got := matchAuthoredDialogLabel(root, "  bienvenido,   viajero "); got != "main" {
		t.Fatalf("node text matched %q, want main", got)
	}
	if got := matchAuthoredDialogLabel(root, "something else"); got != "" {
		t.Fatalf("unexpected match %q", got)
	}
}
