package llmgen

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	npc "github.com/talesmud/talesmud/pkg/entities/npcs"
	"github.com/talesmud/talesmud/pkg/entities/skills"
)

// NPC generation bounds mirror the Creator's npcFactory validator.
const (
	MinNPCLevel      = 1
	MaxNPCLevel      = 100
	maxNPCAbilities  = 3
	maxNPCNameRunes  = 60
	maxNPCDescRunes  = 600
	maxNPCAggroRange = 10
)

var (
	validNPCRoles = map[string]bool{
		"merchant": true, "guard": true, "quest_giver": true, "trainer": true,
		"innkeeper": true, "critter": true, "enemy": true, "boss": true,
	}
	validNPCCreatureTypes = map[string]bool{
		"beast": true, "humanoid": true, "undead": true, "elemental": true,
		"construct": true, "demon": true, "dragon": true, "aberration": true,
	}
	validNPCCombatStyles = map[string]bool{
		"melee": true, "ranged": true, "magic": true, "swarm": true, "brute": true, "agile": true,
	}
	validNPCDifficulties = map[string]bool{
		"trivial": true, "easy": true, "normal": true, "hard": true, "boss": true,
	}
	validNPCStates = map[string]bool{
		npc.StateIdle: true, npc.StateCombat: true, npc.StatePatrol: true,
		npc.StateFleeing: true, npc.StateDead: true,
	}
	validNPCEvents = map[string]bool{
		npc.BehaviorEventAggro: true, npc.BehaviorEventTargetLost: true,
	}
)

// NPCBlueprint is the model-facing shape of one generated NPC template. The
// caller converts it into npc.NPCTemplate before persistence.
type NPCBlueprint struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Role         string         `json:"role"`
	CreatureType string         `json:"creatureType"`
	CombatStyle  string         `json:"combatStyle"`
	Difficulty   string         `json:"difficulty"`
	Level        int32          `json:"level"`
	MaxHP        int32          `json:"maxHp"`
	DamageMin    int32          `json:"damageMin"`
	DamageMax    int32          `json:"damageMax"`
	Aggressive   bool           `json:"aggressive"`
	AggroRadius  int32          `json:"aggroRadius"`
	XPReward     int32          `json:"xpReward"`
	GoldMin      int32          `json:"goldMin"`
	GoldMax      int32          `json:"goldMax"`
	Behavior     *npc.Behavior  `json:"behavior,omitempty"`
	LLM          *npc.LLMConfig `json:"llm,omitempty"`
}

// NPCIssue is one validation problem in a generated NPC blueprint.
type NPCIssue struct {
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
}

// GenerateNPCRequest parameterizes one NPC generation.
type GenerateNPCRequest struct {
	// Name optionally pins the generated name (sanitized as untrusted input).
	Name string
	// Role is one of the Creator roles. QuestGiver forces quest_giver.
	Role string
	// Level is the target NPC level, in [MinNPCLevel, MaxNPCLevel].
	Level int
	// Theme and ZoneID are optional free-text context.
	Theme  string
	ZoneID string
	// QuestGiver marks the NPC as an LLM-enabled quest giver.
	QuestGiver bool
	UserID     string
	RequireLLM bool
}

// NPCGenResult is the outcome of one NPC generation.
type NPCGenResult struct {
	NPC      *npc.NPCTemplate `json:"npc,omitempty"`
	Issues   []NPCIssue       `json:"issues,omitempty"`
	Source   Source           `json:"source"`
	Attempts int              `json:"attempts"`
	Cached   bool             `json:"cached"`
}

// NPCCatalog is the read-only skill view injected into the prompt.
type NPCCatalog struct {
	Skills []CatalogRef
}

// BuildNPCCatalog renders the available skills block. Only ids in this block
// are valid for generated behavior abilities.
func BuildNPCCatalog(cat NPCCatalog) string {
	if len(cat.Skills) == 0 {
		return "SKILLS (0):\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SKILLS (%d):\n", len(cat.Skills))
	for _, ref := range cat.Skills {
		fmt.Fprintf(&b, "  - %s", ref.ID)
		if ref.Name != "" && !strings.EqualFold(ref.Name, ref.ID) {
			fmt.Fprintf(&b, " (%s)", ref.Name)
		}
		if ref.Level > 0 {
			fmt.Fprintf(&b, " [lvl:%d]", ref.Level)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// NPCGenerator orchestrates LLM/deterministic NPC blueprint creation.
type NPCGenerator struct {
	pipe         Generator
	skillExists  func(string) bool
	skillCatalog func() []CatalogRef
}

// NewNPCGenerator wires the generator. The skill catalog comes from the live
// skill registry, so generated abilities only reference executable skills.
func NewNPCGenerator(pipe Generator) *NPCGenerator {
	return &NPCGenerator{
		pipe:         pipe,
		skillExists:  defaultNPCSkillExists,
		skillCatalog: defaultNPCSkillCatalog,
	}
}

func defaultNPCSkillExists(id string) bool {
	s := skills.SkillByID(strings.TrimSpace(id))
	return s != nil && s.Kit == ""
}

func defaultNPCSkillCatalog() []CatalogRef {
	all := skills.AllSkills()
	refs := make([]CatalogRef, 0, len(all))
	for _, s := range all {
		if s == nil || s.Entity == nil || s.Kit != "" {
			continue
		}
		refs = append(refs, CatalogRef{
			ID:    s.ID,
			Name:  s.Name,
			Kind:  "skill",
			Level: int(s.LevelRequired),
		})
	}
	return refs
}

// GenerateNPC creates one NPC template candidate. It never persists: the
// caller decides whether to store the returned template.
func (g *NPCGenerator) GenerateNPC(ctx context.Context, req GenerateNPCRequest) (NPCGenResult, error) {
	if g == nil || g.pipe == nil {
		return NPCGenResult{}, fmt.Errorf("%w: npc generator is not configured", ErrGeneration)
	}
	req.Role = normalizeNPCRole(req.Role)
	if req.QuestGiver {
		req.Role = "quest_giver"
	}
	if err := validateGenerateNPCRequest(req); err != nil {
		return NPCGenResult{}, err
	}

	cat := NPCCatalog{}
	if g.skillCatalog != nil {
		cat.Skills = g.skillCatalog()
	}
	vars := map[string]any{
		"role":       req.Role,
		"level":      req.Level,
		"zone":       truncateRunes(strings.TrimSpace(req.ZoneID), 80),
		"theme":      truncateRunes(strings.TrimSpace(req.Theme), 120),
		"nameHint":   truncateRunes(strings.TrimSpace(req.Name), maxNPCNameRunes),
		"questGiver": req.QuestGiver,
		"skills":     BuildNPCCatalog(cat),
		"_skills":    cat.Skills,
	}

	resp, err := g.pipe.Generate(ctx, Request{
		Task:       TaskNPCGenerate,
		Vars:       vars,
		UserID:     req.UserID,
		RequireLLM: req.RequireLLM,
		Parse:      parseNPCBlueprint,
		Validate:   g.validateNPCBlueprintPayload,
	})
	result := NPCGenResult{Source: resp.Source, Attempts: resp.Attempts, Cached: resp.Cached}
	if err != nil {
		return result, err
	}

	var blueprint NPCBlueprint
	if err := json.Unmarshal(resp.JSON, &blueprint); err != nil {
		return result, fmt.Errorf("%w: %v", ErrGeneration, err)
	}
	applyGenerateNPCRequest(&blueprint, req)
	if issues := g.validateNPCBlueprint(&blueprint); len(issues) > 0 {
		result.Issues = issues
		if errs := errorNPCIssues(issues); len(errs) > 0 {
			return result, fmt.Errorf("%w: %s", ErrGeneration, joinNPCIssues(errs))
		}
	}

	template, err := npcTemplateFromBlueprint(&blueprint)
	if err != nil {
		return result, err
	}
	result.NPC = template
	return result, nil
}

func validateGenerateNPCRequest(req GenerateNPCRequest) error {
	if req.Level < MinNPCLevel || req.Level > MaxNPCLevel {
		return fmt.Errorf("%w: npc level %d out of range [%d, %d]", ErrGeneration, req.Level, MinNPCLevel, MaxNPCLevel)
	}
	if !validNPCRoles[req.Role] {
		return fmt.Errorf("%w: unknown npc role %q", ErrGeneration, req.Role)
	}
	return nil
}

func normalizeNPCRole(role string) string {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return "enemy"
	}
	return role
}

func (g *NPCGenerator) validateNPCBlueprintPayload(_ context.Context, req Request, payload json.RawMessage) []Issue {
	var b NPCBlueprint
	if err := json.Unmarshal(payload, &b); err != nil {
		return []Issue{{Severity: "error", Code: "invalid_json", Message: err.Error()}}
	}
	// Apply request-owned fields before validation so a model that echoes a
	// different level/role cannot redirect the admin's intent.
	applyGenerateNPCRequest(&b, GenerateNPCRequest{
		Name:       stringVar(req.Vars, "nameHint"),
		Role:       stringVar(req.Vars, "role"),
		Level:      intVar(req.Vars, "level"),
		ZoneID:     stringVar(req.Vars, "zone"),
		QuestGiver: boolVar(req.Vars, "questGiver"),
	})
	issues := g.validateNPCBlueprint(&b)
	out := make([]Issue, 0, len(issues))
	for _, issue := range issues {
		out = append(out, Issue{
			Severity: issue.Severity,
			Path:     issue.Path,
			Code:     issue.Code,
			Message:  issue.Message,
		})
	}
	return out
}

// ValidateNPCBlueprint checks the structural and numeric invariants shared by
// model output and deterministic fallback.
func ValidateNPCBlueprint(b *NPCBlueprint) []NPCIssue {
	return validateNPCBlueprint(b, nil)
}

func (g *NPCGenerator) validateNPCBlueprint(b *NPCBlueprint) []NPCIssue {
	var skillExists func(string) bool
	if g != nil {
		skillExists = g.skillExists
	}
	return validateNPCBlueprint(b, skillExists)
}

func validateNPCBlueprint(b *NPCBlueprint, skillExists func(string) bool) []NPCIssue {
	var issues []NPCIssue
	add := func(path, code, message string) {
		issues = append(issues, NPCIssue{Severity: "error", Path: path, Code: code, Message: message})
	}
	if b == nil {
		add("", "missing_npc", "No se generó ningún NPC.")
		return issues
	}
	b.Name = strings.TrimSpace(b.Name)
	b.Description = strings.TrimSpace(b.Description)
	if b.Name == "" {
		add("name", "missing_name", "El NPC necesita un nombre.")
	} else if len([]rune(b.Name)) > maxNPCNameRunes {
		add("name", "name_too_long", fmt.Sprintf("El nombre supera %d caracteres.", maxNPCNameRunes))
	}
	if b.Description == "" {
		add("description", "missing_description", "El NPC necesita una descripción.")
	} else if len([]rune(b.Description)) > maxNPCDescRunes {
		add("description", "description_too_long", fmt.Sprintf("La descripción supera %d caracteres.", maxNPCDescRunes))
	}
	if !validNPCRoles[b.Role] {
		add("role", "invalid_role", fmt.Sprintf("Rol inválido: %q.", b.Role))
	}
	if !validNPCCreatureTypes[b.CreatureType] {
		add("creatureType", "invalid_creature_type", fmt.Sprintf("Tipo de criatura inválido: %q.", b.CreatureType))
	}
	if !validNPCCombatStyles[b.CombatStyle] {
		add("combatStyle", "invalid_combat_style", fmt.Sprintf("Estilo de combate inválido: %q.", b.CombatStyle))
	}
	if !validNPCDifficulties[b.Difficulty] {
		add("difficulty", "invalid_difficulty", fmt.Sprintf("Dificultad inválida: %q.", b.Difficulty))
	}
	if b.Level < MinNPCLevel || b.Level > MaxNPCLevel {
		add("level", "level_out_of_range", fmt.Sprintf("Nivel fuera de rango [%d,%d].", MinNPCLevel, MaxNPCLevel))
	}
	if b.MaxHP < 1 || b.MaxHP > 1000000 {
		add("maxHp", "max_hp_out_of_range", "maxHp debe estar entre 1 y 1000000.")
	}
	if b.DamageMin < 0 || b.DamageMax < 0 || b.DamageMin > 100000 || b.DamageMax > 100000 {
		add("damage", "damage_out_of_range", "El daño debe estar entre 0 y 100000.")
	}
	if b.DamageMax < b.DamageMin {
		add("damageMax", "damage_order", "damageMax debe ser mayor o igual a damageMin.")
	}
	if b.AggroRadius < 0 || b.AggroRadius > maxNPCAggroRange {
		add("aggroRadius", "aggro_radius_out_of_range", fmt.Sprintf("aggroRadius debe estar entre 0 y %d.", maxNPCAggroRange))
	}
	if b.XPReward < 0 || b.XPReward > 1000000000 {
		add("xpReward", "xp_out_of_range", "xpReward debe estar entre 0 y 1000000000.")
	}
	if b.GoldMin < 0 || b.GoldMax < 0 || b.GoldMin > 1000000000 || b.GoldMax > 1000000000 {
		add("gold", "gold_out_of_range", "El oro debe estar entre 0 y 1000000000.")
	}
	if b.GoldMax < b.GoldMin {
		add("goldMax", "gold_order", "goldMax debe ser mayor o igual a goldMin.")
	}
	if b.Behavior != nil {
		normalized := b.Behavior.Normalize()
		if len(normalized.Abilities) > maxNPCAbilities {
			add("behavior.abilities", "too_many_abilities", fmt.Sprintf("Se permiten como máximo %d habilidades.", maxNPCAbilities))
		}
		for i, tr := range normalized.StateMachine {
			path := fmt.Sprintf("behavior.stateMachine[%d]", i)
			if !validNPCStates[tr.From] || !validNPCStates[tr.To] {
				add(path, "invalid_state", "Los estados deben ser idle, combat, patrol, fleeing o dead.")
			}
			if !validNPCEvents[tr.Event] {
				add(path, "invalid_event", "El evento debe ser aggro o target_lost.")
			}
		}
		for i, ability := range normalized.Abilities {
			path := fmt.Sprintf("behavior.abilities[%d]", i)
			if ability.ID == "" {
				add(path, "missing_ability_id", "Cada habilidad necesita un id.")
				continue
			}
			if skillExists != nil && !skillExists(ability.ID) {
				add(path, "unknown_skill", fmt.Sprintf("La habilidad %q no existe en el catálogo de skills.", ability.ID))
			}
		}
		if normalized.Aggro.Radius < 0 || normalized.Aggro.Radius > maxNPCAggroRange {
			add("behavior.aggro.radius", "aggro_radius_out_of_range", fmt.Sprintf("El radio de aggro debe estar entre 0 y %d.", maxNPCAggroRange))
		}
	}
	return issues
}

func applyGenerateNPCRequest(b *NPCBlueprint, req GenerateNPCRequest) {
	if b == nil {
		return
	}
	req.Role = normalizeNPCRole(req.Role)
	if req.QuestGiver {
		req.Role = "quest_giver"
	}
	if role := req.Role; validNPCRoles[role] {
		b.Role = role
	}
	if strings.TrimSpace(req.Name) != "" {
		b.Name = strings.TrimSpace(req.Name)
	}
	b.Level = int32(req.Level)
	b.CreatureType = strings.ToLower(strings.TrimSpace(b.CreatureType))
	b.CombatStyle = strings.ToLower(strings.TrimSpace(b.CombatStyle))
	b.Difficulty = strings.ToLower(strings.TrimSpace(b.Difficulty))
	if b.CreatureType == "" {
		b.CreatureType = "humanoid"
	}
	if b.CombatStyle == "" {
		b.CombatStyle = "melee"
	}
	if b.Difficulty == "" {
		b.Difficulty = "normal"
	}
	switch b.Role {
	case "enemy", "boss":
		b.Aggressive = true
		if b.Difficulty == "normal" && b.Role == "boss" {
			b.Difficulty = "boss"
		}
	case "merchant", "guard", "quest_giver", "trainer", "innkeeper", "critter":
		b.Aggressive = false
	}
	if b.Behavior == nil {
		b.Behavior = defaultNPCBehavior(b.Role)
	} else {
		b.Behavior = b.Behavior.Normalize()
	}
	if b.Behavior != nil && b.Behavior.Aggro.Radius <= 0 && b.AggroRadius > 0 {
		b.Behavior.Aggro.Radius = int(b.AggroRadius)
	}
	if b.Aggressive && b.AggroRadius <= 0 && (b.Behavior == nil || b.Behavior.Aggro.Radius <= 0) {
		b.AggroRadius = 3
		if b.Behavior != nil {
			b.Behavior.Aggro.Radius = 3
		}
	}
	if b.Behavior != nil && b.Behavior.Aggro.Radius > 0 {
		b.AggroRadius = int32(b.Behavior.Aggro.Radius)
	}
	if req.QuestGiver || b.Role == "quest_giver" {
		if b.LLM == nil {
			b.LLM = &npc.LLMConfig{}
		}
		b.LLM.Enabled = true
		if strings.TrimSpace(b.LLM.Persona) == "" {
			b.LLM.Persona = "Soy un heraldo que busca aventureros capaces de ayudar a la región."
		}
		if strings.TrimSpace(b.LLM.Voice) == "" {
			b.LLM.Voice = "formal"
		}
		if len(b.LLM.Goals) == 0 {
			b.LLM.Goals = []string{"Ofrecer una tarea a los viajeros."}
		}
	}
}

func defaultNPCBehavior(role string) *npc.Behavior {
	behavior := &npc.Behavior{
		StateMachine: []npc.BehaviorTransition{},
		Aggro:        npc.BehaviorAggro{Conditions: []string{}},
		Abilities:    []npc.BehaviorAbility{},
	}
	if role == "enemy" || role == "boss" {
		behavior.StateMachine = []npc.BehaviorTransition{
			{From: npc.StateIdle, Event: npc.BehaviorEventAggro, To: npc.StateCombat},
			{From: npc.StateCombat, Event: npc.BehaviorEventTargetLost, To: npc.StateIdle},
		}
		behavior.Aggro.Radius = 3
	}
	return behavior
}

func npcTemplateFromBlueprint(b *NPCBlueprint) (*npc.NPCTemplate, error) {
	if b == nil {
		return nil, fmt.Errorf("%w: missing npc blueprint", ErrGeneration)
	}
	behavior := b.Behavior
	if behavior == nil {
		behavior = defaultNPCBehavior(b.Role)
	}
	behavior = behavior.Normalize()
	behaviorJSON, err := json.Marshal(behavior)
	if err != nil {
		return nil, fmt.Errorf("%w: encode behavior: %v", ErrGeneration, err)
	}
	scalingJSON, err := json.Marshal(map[string]any{"targetLevel": b.Level})
	if err != nil {
		return nil, fmt.Errorf("%w: encode scaling: %v", ErrGeneration, err)
	}
	aggroRadius := int32(behavior.Aggro.Radius)
	if aggroRadius <= 0 {
		aggroRadius = b.AggroRadius
	}
	return &npc.NPCTemplate{
		Name:         strings.TrimSpace(b.Name),
		Description:  strings.TrimSpace(b.Description),
		Role:         b.Role,
		CreatureType: b.CreatureType,
		CombatStyle:  b.CombatStyle,
		Difficulty:   b.Difficulty,
		Level:        b.Level,
		MaxHp:        b.MaxHP,
		DamageMin:    b.DamageMin,
		DamageMax:    b.DamageMax,
		Aggressive:   b.Aggressive,
		AggroRadius:  aggroRadius,
		XpReward:     b.XPReward,
		GoldMin:      b.GoldMin,
		GoldMax:      b.GoldMax,
		SpawnCount:   1,
		Behavior:     behaviorJSON,
		Scaling:      scalingJSON,
		LLM:          b.LLM.Clone(),
		IsTemplate:   true,
	}, nil
}

func parseNPCBlueprint(raw string) (json.RawMessage, error) {
	return ExtractJSON(raw)
}

func deterministicNPCBlueprint(vars map[string]any) NPCBlueprint {
	role := normalizeNPCRole(stringVar(vars, "role"))
	level := intVar(vars, "level")
	if level < MinNPCLevel {
		level = MinNPCLevel
	}
	zone := strings.TrimSpace(stringVar(vars, "zone"))
	if zone == "" {
		zone = "la comarca"
	}
	questGiver := boolVar(vars, "questGiver")
	if questGiver {
		role = "quest_giver"
	}
	name, desc := deterministicNPCFlavor(role, zone)
	name = truncateRunes(name, maxNPCNameRunes)
	b := NPCBlueprint{
		Name:         name,
		Description:  desc,
		Role:         role,
		CreatureType: "humanoid",
		CombatStyle:  "melee",
		Difficulty:   "normal",
		Level:        int32(level),
		MaxHP:        int32(20 + level*15),
		DamageMin:    int32(maxInt(1, level/2)),
		DamageMax:    int32(level*2 + 2),
		Aggressive:   role == "enemy" || role == "boss",
		AggroRadius:  0,
		XPReward:     int32(level * 10),
		GoldMin:      0,
		GoldMax:      int32(level * 2),
		Behavior:     defaultNPCBehavior(role),
	}
	if b.Aggressive {
		b.AggroRadius = 3
	}
	if role == "boss" {
		b.Difficulty = "boss"
		b.CreatureType = "demon"
		b.MaxHP = int32(80 + level*30)
		b.DamageMin = int32(level)
		b.DamageMax = int32(level*3 + 3)
		b.XPReward = int32(level * 25)
		b.GoldMax = int32(level * 5)
	}
	if questGiver {
		b.LLM = &npc.LLMConfig{
			Enabled: true,
			Persona: "Soy un heraldo que busca aventureros capaces de ayudar a la región.",
			Voice:   "formal",
			Goals:   []string{"Ofrecer una tarea a los viajeros."},
		}
	}
	return b
}

func deterministicNPCFlavor(role, zone string) (string, string) {
	switch role {
	case "merchant":
		return "Mercader de " + zone, "Un mercader de mirada rápida y balanzas siempre a mano ofrece sus productos a quien pase."
	case "guard":
		return "Guardia de " + zone, "Un guardia de armadura gastada vigila el camino sin apartar la vista de los desconocidos."
	case "quest_giver":
		return "Heraldo de " + zone, "Un heraldo aguarda noticias y busca manos dispuestas para una tarea urgente."
	case "trainer":
		return "Maestro de " + zone, "Un maestro de oficio observa a los recién llegados con paciencia exigente."
	case "innkeeper":
		return "Posadero de " + zone, "El posadero limpia una jarra mientras escucha todo lo que se dice en la sala."
	case "critter":
		return "Criatura de " + zone, "Una criatura pequeña y esquiva revolotea entre los rincones del lugar."
	case "boss":
		return "Señor de " + zone, "Una presencia imponente domina la zona; su sola mirada basta para helar la sangre."
	default:
		return "Acechador de " + zone, "Una figura hostil acecha entre las sombras, lista para abalanzarse sobre los incautos."
	}
}

func errorNPCIssues(issues []NPCIssue) []NPCIssue {
	errs := make([]NPCIssue, 0, len(issues))
	for _, issue := range issues {
		if strings.EqualFold(issue.Severity, "error") {
			errs = append(errs, issue)
		}
	}
	return errs
}

func joinNPCIssues(issues []NPCIssue) string {
	parts := make([]string, 0, len(issues))
	for _, issue := range issues {
		if issue.Path != "" {
			parts = append(parts, issue.Path+": "+issue.Message)
			continue
		}
		parts = append(parts, issue.Message)
	}
	return strings.Join(parts, "; ")
}

func intVar(vars map[string]any, key string) int {
	switch v := vars[key].(type) {
	case int:
		return v
	case int32:
		return int(v)
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		var n int
		_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &n)
		return n
	}
	return 0
}

func boolVar(vars map[string]any, key string) bool {
	switch v := vars[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1"
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max]))
}
