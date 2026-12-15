package llmgen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/talesmud/talesmud/pkg/entities/dialogs"
	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/quests"
	"github.com/talesmud/talesmud/pkg/service/llmprompt"
)

const (
	maxDialogNodes     = 25
	maxDialogOptions   = 4
	maxDialogDepth     = 5
	maxDialogNameRunes = 80
	maxDialogTextRunes = 500
)

// DialogIssue is one validation problem in a generated dialog tree.
type DialogIssue struct {
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
}

// GenerateDialogRequest parameterizes one dialog generation.
type GenerateDialogRequest struct {
	NPCID   string
	NPCName string
	Goal    string
	Theme   string
	UserID  string
	// RequireLLM disables the deterministic fallback.
	RequireLLM bool
	// EligibleQuests is the small NPC-scoped quest catalog the model may reference.
	EligibleQuests []CatalogRef
}

// DialogGenResult is the outcome of one dialog generation.
type DialogGenResult struct {
	Dialog   *dialogs.Dialog `json:"dialog,omitempty"`
	Issues   []DialogIssue   `json:"issues,omitempty"`
	Source   Source          `json:"source"`
	Attempts int             `json:"attempts"`
	Cached   bool            `json:"cached"`
}

// DialogValidator validates a dialog against the live world (quest refs,
// duplicate/conflicting node IDs). Injected by server wiring.
type DialogValidator func(dialog *dialogs.Dialog) []DialogIssue

// DialogGenerator orchestrates LLM/deterministic dialog creation.
type DialogGenerator struct {
	pipe     Generator
	validate DialogValidator
}

// NewDialogGenerator wires the generator. validate is required for world checks.
func NewDialogGenerator(pipe Generator, validate DialogValidator) *DialogGenerator {
	return &DialogGenerator{pipe: pipe, validate: validate}
}

// BuildDialogQuestCatalog renders the eligible quests block for the prompt.
func BuildDialogQuestCatalog(questsList []CatalogRef) string {
	if len(questsList) == 0 {
		return "ELIGIBLE QUESTS (0): (none)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ELIGIBLE QUESTS (%d):\n", len(questsList))
	for _, ref := range questsList {
		fmt.Fprintf(&b, "  - %s", ref.ID)
		if ref.Name != "" && !strings.EqualFold(ref.Name, ref.ID) {
			fmt.Fprintf(&b, " (%s)", ref.Name)
		}
		if ref.Area != "" {
			fmt.Fprintf(&b, " [%s]", ref.Area)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func dialogAllowedQuestIDs(catalog []CatalogRef) map[string]bool {
	ids := make(map[string]bool, len(catalog))
	for _, ref := range catalog {
		if id := strings.TrimSpace(ref.ID); id != "" {
			ids[id] = true
		}
	}
	return ids
}

// EligibleQuestsForNPC filters a quest catalog to quests offered by the given NPC.
// It matches by NPCID (preferred) and falls back to NPC name for legacy data.
func EligibleQuestsForNPC(all []*quests.Quest, npcTemplate *npc.NPCTemplate) []CatalogRef {
	if npcTemplate == nil {
		return nil
	}
	npcID := strings.TrimSpace(npcTemplate.ID)
	npcName := strings.TrimSpace(npcTemplate.Name)
	refs := make([]CatalogRef, 0)
	for _, q := range all {
		if q == nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(q.Source.Type)) != "npc" {
			continue
		}
		sourceID := strings.TrimSpace(q.Source.NPCID)
		if sourceID == "" {
			continue
		}
		match := (npcID != "" && sourceID == npcID) || (npcName != "" && strings.EqualFold(sourceID, npcName))
		if !match {
			continue
		}
		name := strings.TrimSpace(q.Name)
		if name == "" {
			name = q.ID
		}
		desc := strings.TrimSpace(q.Description)
		if len([]rune(desc)) > 80 {
			desc = string([]rune(desc)[:80])
		}
		label := name
		if desc != "" {
			label = name + " - " + desc
		}
		refs = append(refs, CatalogRef{ID: q.ID, Name: label, Kind: "quest", Area: q.Area})
	}
	return refs
}

// GenerateDialog creates one dialog candidate. It never persists.
func (g *DialogGenerator) GenerateDialog(ctx context.Context, req GenerateDialogRequest) (DialogGenResult, error) {
	if g == nil || g.pipe == nil {
		return DialogGenResult{}, fmt.Errorf("%w: dialog generator is not configured", ErrGeneration)
	}
	if err := validateGenerateDialogRequest(req); err != nil {
		return DialogGenResult{}, err
	}

	allowed := dialogAllowedQuestIDs(req.EligibleQuests)
	vars := map[string]any{
		"npcName":          strings.TrimSpace(req.NPCName),
		"npcId":            strings.TrimSpace(req.NPCID),
		"goal":             strings.TrimSpace(req.Goal),
		"theme":            strings.TrimSpace(req.Theme),
		"quests":           BuildDialogQuestCatalog(req.EligibleQuests),
		"_allowedQuestIDs": allowed,
		"_eligibleQuests":  req.EligibleQuests,
		"_npcName":         strings.TrimSpace(req.NPCName),
	}

	resp, err := g.pipe.Generate(ctx, Request{
		Task:       TaskDialogGenerate,
		Vars:       vars,
		UserID:     req.UserID,
		RequireLLM: req.RequireLLM,
		Parse:      parseDialogJSON,
		Validate:   validateDialogPayload,
		Fallback:   deterministicDialogFallback(req),
	})
	result := DialogGenResult{Source: resp.Source, Attempts: resp.Attempts, Cached: resp.Cached}
	if err != nil {
		return result, err
	}

	var dialog dialogs.Dialog
	if err := json.Unmarshal(resp.JSON, &dialog); err != nil {
		return result, fmt.Errorf("%w: %v", ErrGeneration, err)
	}
	normalizeDialog(&dialog, req, allowed)

	issues := g.validateDialog(&dialog, allowed)
	if len(issues) > 0 {
		result.Issues = append(result.Issues, issues...)
		if errs := errorDialogIssues(issues); len(errs) > 0 {
			return result, fmt.Errorf("%w: %s", ErrGeneration, joinDialogIssues(errs))
		}
	}
	result.Dialog = &dialog
	return result, nil
}

func validateGenerateDialogRequest(req GenerateDialogRequest) error {
	if strings.TrimSpace(req.NPCID) == "" {
		return fmt.Errorf("%w: npcId is required", ErrGeneration)
	}
	if strings.TrimSpace(req.NPCName) == "" {
		return fmt.Errorf("%w: npc name is required", ErrGeneration)
	}
	return nil
}

func parseDialogJSON(raw string) (json.RawMessage, error) {
	payload, err := ExtractJSON(raw)
	if err != nil {
		return nil, err
	}
	var d dialogs.Dialog
	if err := json.Unmarshal(payload, &d); err != nil {
		return nil, fmt.Errorf("invalid dialog JSON: %w", err)
	}
	return payload, nil
}

func validateDialogPayload(_ context.Context, req Request, payload json.RawMessage) []Issue {
	var d dialogs.Dialog
	if err := json.Unmarshal(payload, &d); err != nil {
		return []Issue{{Severity: "error", Code: "invalid_json", Message: err.Error()}}
	}
	allowed, _ := req.Vars["_allowedQuestIDs"].(map[string]bool)
	issues := collectDialogIssues(&d, allowed)
	out := make([]Issue, 0, len(issues))
	for _, is := range issues {
		if is.Severity == "error" {
			out = append(out, Issue{Severity: "error", Path: is.Path, Code: is.Code, Message: is.Message})
		}
	}
	return out
}

func (g *DialogGenerator) validateDialog(dialog *dialogs.Dialog, allowed map[string]bool) []DialogIssue {
	issues := collectDialogIssues(dialog, allowed)
	if g != nil && g.validate != nil {
		issues = append(issues, g.validate(dialog)...)
	}
	return issues
}

func collectDialogIssues(dialog *dialogs.Dialog, allowed map[string]bool) []DialogIssue {
	if dialog == nil {
		return []DialogIssue{{Severity: "error", Code: "missing_dialog", Message: "Dialog is required."}}
	}
	var issues []DialogIssue
	add := func(sev, path, code, msg string) {
		issues = append(issues, DialogIssue{Severity: sev, Path: path, Code: code, Message: msg})
	}

	seen := map[string]bool{}
	count := 0
	var walk func(node *dialogs.Dialog, path string, depth int)
	walk = func(node *dialogs.Dialog, path string, depth int) {
		if node == nil {
			return
		}
		count++
		if count > maxDialogNodes {
			add("error", path, "too_many_nodes", fmt.Sprintf("Dialog exceeds %d nodes.", maxDialogNodes))
			return
		}
		if depth > maxDialogDepth {
			add("error", path, "max_depth", fmt.Sprintf("Dialog exceeds max depth %d.", maxDialogDepth))
			return
		}
		if strings.TrimSpace(node.Text) == "" {
			add("error", path+".text", "missing_text", "Dialog node text is required.")
		}
		nodeID := strings.TrimSpace(node.NodeID)
		if nodeID != "" {
			if seen[nodeID] {
				// duplicate conflict detection is handled by validation.ValidateDialog; keep a soft warning here.
			}
			seen[nodeID] = true
		}
		if len(node.Options) > maxDialogOptions {
			add("error", path+".options", "too_many_options", fmt.Sprintf("Dialog node has more than %d options.", maxDialogOptions))
		}
		validActions := map[string]bool{"accept": true, "complete": true, "progress": true}
		for i, opt := range node.Options {
			optPath := fmt.Sprintf("%s.options[%d]", path, i)
			if opt == nil {
				add("error", optPath, "missing_option", "Dialog option is required.")
				continue
			}
			if strings.TrimSpace(opt.Text) == "" {
				add("error", optPath+".text", "missing_option_text", "Dialog option text is required.")
			}
			action := strings.ToLower(strings.TrimSpace(opt.Action))
			questID := strings.TrimSpace(opt.QuestID)
			if action != "" && !validActions[action] {
				add("error", optPath+".action", "invalid_action", "Dialog action must be accept, complete, or progress.")
			}
			if action != "" && questID == "" {
				add("error", optPath+".action", "action_without_quest", "Dialog action requires a questId.")
			}
			if questID != "" && len(allowed) > 0 && !allowed[questID] {
				add("error", optPath+".questId", "unknown_quest", "Dialog references a quest outside the NPC's eligible quest catalog.")
			}
			if opt.Answer != nil {
				walk(opt.Answer, optPath+".answer", depth+1)
			}
		}
		if node.Answer != nil {
			walk(node.Answer, path+".answer", depth+1)
		}
	}
	walk(dialog, "root", 1)

	// require at least one exit path
	if !dialogHasExit(dialog, map[*dialogs.Dialog]bool{}) {
		add("error", "root", "missing_exit", "Dialog must include at least one exit path.")
	}
	return issues
}

func dialogHasExit(node *dialogs.Dialog, seen map[*dialogs.Dialog]bool) bool {
	if node == nil || seen[node] {
		return false
	}
	seen[node] = true
	if node.IsDialogExit != nil && *node.IsDialogExit {
		return true
	}
	for _, opt := range node.Options {
		if opt == nil {
			continue
		}
		if opt.IsDialogExit != nil && *opt.IsDialogExit {
			return true
		}
		if opt.Answer != nil && dialogHasExit(opt.Answer, seen) {
			return true
		}
	}
	if node.Answer != nil && dialogHasExit(node.Answer, seen) {
		return true
	}
	// leaf with no options and no answer is treated as terminal exit after normalization.
	if len(node.Options) == 0 && node.Answer == nil {
		return true
	}
	return false
}

func normalizeDialog(dialog *dialogs.Dialog, req GenerateDialogRequest, allowed map[string]bool) {
	if dialog == nil {
		return
	}
	dialog.Name = strings.TrimSpace(dialog.Name)
	if dialog.Name == "" {
		name := strings.TrimSpace(req.NPCName)
		if name == "" {
			name = "NPC"
		}
		dialog.Name = "Dialogo de " + name
	}
	dialog.Name = truncateRunes(dialog.Name, maxDialogNameRunes)
	if strings.TrimSpace(dialog.NodeID) == "" {
		dialog.NodeID = "root"
	}
	dialog.Text = truncateRunes(strings.TrimSpace(dialog.Text), maxDialogTextRunes)

	counter := 0
	seenIDs := map[string]bool{}
	var walk func(node *dialogs.Dialog, depth int)
	walk = func(node *dialogs.Dialog, depth int) {
		if node == nil {
			return
		}
		node.NodeID = strings.TrimSpace(node.NodeID)
		if node.NodeID == "" {
			for {
				counter++
				candidate := fmt.Sprintf("node_%d", counter)
				if !seenIDs[candidate] {
					node.NodeID = candidate
					break
				}
			}
		}
		// keep duplicate IDs as-is for validator visibility? normalize to stable unique only when empty.
		seenIDs[node.NodeID] = true
		node.Text = truncateRunes(strings.TrimSpace(node.Text), maxDialogTextRunes)
		if len(node.Options) > maxDialogOptions {
			node.Options = node.Options[:maxDialogOptions]
		}
		validActions := map[string]bool{"accept": true, "complete": true, "progress": true}
		cleaned := make([]*dialogs.Dialog, 0, len(node.Options))
		for _, opt := range node.Options {
			if opt == nil {
				continue
			}
			opt.Text = truncateRunes(strings.TrimSpace(opt.Text), maxDialogTextRunes)
			opt.QuestID = strings.TrimSpace(opt.QuestID)
			opt.Action = strings.TrimSpace(strings.ToLower(opt.Action))
			if opt.Action != "" && !validActions[opt.Action] {
				opt.Action = ""
			}
			// keep unknown questId for validation to reject; only drop action when questId missing
			if opt.QuestID == "" {
				opt.Action = ""
			}
			if opt.Action != "" && opt.QuestID == "" {
				opt.Action = ""
			}
			if opt.Text == "" && opt.Answer == nil && len(opt.Options) == 0 && opt.QuestID == "" {
				continue
			}
			if opt.NodeID == "" {
				counter++
				opt.NodeID = fmt.Sprintf("opt_%d", counter)
			}
			if opt.Answer != nil {
				if depth+1 >= maxDialogDepth {
					opt.Answer.Options = nil
					opt.Answer.Answer = nil
					if opt.Answer.IsDialogExit == nil {
						opt.Answer.IsDialogExit = dialogs.RefTrue()
					}
				}
				walk(opt.Answer, depth+1)
				ensureTerminalExit(opt.Answer)
			}
			cleaned = append(cleaned, opt)
		}
		node.Options = cleaned
		if node.Answer != nil {
			if depth+1 >= maxDialogDepth {
				node.Answer.Options = nil
				node.Answer.Answer = nil
				if node.Answer.IsDialogExit == nil {
					node.Answer.IsDialogExit = dialogs.RefTrue()
				}
			}
			walk(node.Answer, depth+1)
			ensureTerminalExit(node.Answer)
		}
		ensureTerminalExit(node)
	}
	walk(dialog, 1)
	// cap total nodes by trimming deepest branches (simple pass: recount and prune)
	pruneDialog(dialog, 1, &[]int{0}[0])
}

func ensureTerminalExit(node *dialogs.Dialog) {
	if node == nil {
		return
	}
	if len(node.Options) == 0 && node.Answer == nil {
		if node.IsDialogExit == nil {
			node.IsDialogExit = dialogs.RefTrue()
		}
	}
}

func pruneDialog(node *dialogs.Dialog, depth int, count *int) {
	if node == nil {
		return
	}
	*count++
	if *count > maxDialogNodes || depth > maxDialogDepth {
		node.Options = nil
		node.Answer = nil
		node.IsDialogExit = dialogs.RefTrue()
		return
	}
	for _, opt := range node.Options {
		if opt == nil {
			continue
		}
		if opt.Answer != nil {
			pruneDialog(opt.Answer, depth+1, count)
		}
	}
	if node.Answer != nil {
		pruneDialog(node.Answer, depth+1, count)
	}
}

func deterministicDialogFallback(req GenerateDialogRequest) FallbackFunc {
	return func(_ Request, _ llmprompt.Rendered) (Response, error) {
		dialog := deterministicDialog(req)
		payload, err := json.Marshal(dialog)
		if err != nil {
			return Response{}, err
		}
		return Response{
			Task:   TaskDialogGenerate,
			Text:   string(payload),
			JSON:   payload,
			Source: SourceDeterministic,
		}, nil
	}
}

func deterministicDialog(req GenerateDialogRequest) *dialogs.Dialog {
	npcName := strings.TrimSpace(req.NPCName)
	if npcName == "" {
		npcName = "el NPC"
	}
	greeting := fmt.Sprintf("Saludos, viajero. Soy %s. ¿En qué puedo ayudarte?", npcName)
	if theme := strings.TrimSpace(req.Theme); theme != "" {
		greeting = fmt.Sprintf("Saludos, viajero. Soy %s. Por estos lares se habla de %s.", npcName, truncateRunes(theme, 60))
	}
	options := []*dialogs.Dialog{
		{
			NodeID: "farewell",
			Text:   "Solo pasaba a saludar.",
			Answer: &dialogs.Dialog{
				NodeID:       "farewell_answer",
				Text:         "Que los caminos te sean favorables.",
				IsDialogExit: dialogs.RefTrue(),
			},
		},
	}
	if len(req.EligibleQuests) > 0 {
		q := req.EligibleQuests[0]
		qName := strings.TrimSpace(q.Name)
		if qName == "" {
			qName = "una tarea"
		}
		options = append([]*dialogs.Dialog{{
			NodeID:  "offer_quest",
			Text:    "¿Tienes algún encargo para mí?",
			QuestID: q.ID,
			Action:  "accept",
			Answer: &dialogs.Dialog{
				NodeID: "offer_quest_answer",
				Text:   fmt.Sprintf("Sí. Necesito ayuda con: %s.", qName),
				Options: []*dialogs.Dialog{
					{
						NodeID: "offer_quest_accept",
						Text:   "Acepto el encargo.",
						Answer: &dialogs.Dialog{
							NodeID:       "offer_quest_accepted",
							Text:         "Excelente. Vuelve cuando hayas cumplido.",
							IsDialogExit: dialogs.RefTrue(),
						},
					},
					{
						NodeID: "offer_quest_decline",
						Text:   "Ahora no puedo.",
						Answer: &dialogs.Dialog{
							NodeID:       "offer_quest_declined",
							Text:         "Entiendo. Aquí estaré si cambias de idea.",
							IsDialogExit: dialogs.RefTrue(),
						},
					},
				},
			},
		}}, options...)
	}
	return &dialogs.Dialog{
		Name:    "Dialogo de " + truncateRunes(npcName, maxNPCNameRunes),
		NodeID:  "root",
		Text:    greeting,
		Options: options,
	}
}

func errorDialogIssues(issues []DialogIssue) []DialogIssue {
	var errs []DialogIssue
	for _, is := range issues {
		if is.Severity == "error" {
			errs = append(errs, is)
		}
	}
	return errs
}

func joinDialogIssues(issues []DialogIssue) string {
	parts := make([]string, 0, len(issues))
	for _, is := range issues {
		msg := strings.TrimSpace(is.Message)
		if msg == "" {
			msg = is.Code
		}
		if is.Path != "" {
			msg = is.Path + ": " + msg
		}
		parts = append(parts, msg)
	}
	return strings.Join(parts, "; ")
}
