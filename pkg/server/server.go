package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/handlers"
	log "github.com/sirupsen/logrus"

	"github.com/talesmud/talesmud/pkg/authlocal"
	"github.com/talesmud/talesmud/pkg/authsession"
	"github.com/talesmud/talesmud/pkg/classkit"
	dbsqlite "github.com/talesmud/talesmud/pkg/db/sqlite"
	"github.com/talesmud/talesmud/pkg/devicecode"
	dungeonent "github.com/talesmud/talesmud/pkg/entities/dungeons"
	"github.com/talesmud/talesmud/pkg/gamemode"
	mud "github.com/talesmud/talesmud/pkg/mudserver"
	"github.com/talesmud/talesmud/pkg/mudserver/game"
	"github.com/talesmud/talesmud/pkg/repository"
	"github.com/talesmud/talesmud/pkg/resources"
	"github.com/talesmud/talesmud/pkg/ruleset"
	"github.com/talesmud/talesmud/pkg/scripts/runner"
	"github.com/talesmud/talesmud/pkg/server/handler"
	"github.com/talesmud/talesmud/pkg/service"
	"github.com/talesmud/talesmud/pkg/sshgate"
	"github.com/talesmud/talesmud/pkg/sshkeys"
	"github.com/talesmud/talesmud/pkg/util"
	"github.com/talesmud/talesmud/pkg/webui"
	"github.com/talesmud/talesmud/pkg/webuiplay"
)

// App ... main application structure
type App interface {
	Run()
}

type app struct {
	Router        *gin.Engine
	Facade        service.Facade
	mud           mud.MUDServer
	tickets       *TicketStore
	localAuth     *authlocal.Service
	sessions      *authsession.Service
	devices       *devicecode.Store
	deviceAPI     *handler.DeviceAPI
	resetByMail   bool
	contentHealth repository.ContentHealthRepository
	db            *dbsqlite.Client
	ssh           *sshgate.Gate
	sshAPI        *handler.SSHAPI
	userMgmt      *handler.UserManagementHandler
}

func adminAuthMiddleware() gin.HandlerFunc {
	user := strings.TrimSpace(os.Getenv("ADMIN_USER"))
	pass := strings.TrimSpace(os.Getenv("ADMIN_PASSWORD"))
	if user == "" || pass == "" {
		return func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "admin import/export credentials are not configured",
			})
		}
	}
	if adminCredentialsInsecure(user, pass) {
		return func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": "admin import/export credentials are insecure",
			})
		}
	}
	return gin.BasicAuth(gin.Accounts{user: pass})
}

// optionalAuth authenticates a public route when an Authorization bearer token
// is present, but leaves anonymous requests untouched. GET /api/classes uses
// it to return the full creator DTO on the same public path as the catalog.
func optionalAuth(facade service.Facade, sessions *authsession.Service) gin.HandlerFunc {
	auth := AuthMiddleware(facade, sessions)
	return func(c *gin.Context) {
		if bearerToken(c) == "" {
			c.Next()
			return
		}
		auth(c)
	}
}

func adminCredentialsInsecure(user, pass string) bool {
	if len(pass) < 12 {
		return true
	}
	weak := map[string]bool{"admin": true, "password": true, "changeme": true}
	return weak[strings.ToLower(strings.TrimSpace(user))] ||
		weak[strings.ToLower(strings.TrimSpace(pass))]
}

// trustedProxies keeps the master-era helper name; game-mode YAML / env win via gamemode.
func trustedProxies() []string {
	return gamemode.TrustedProxies()
}

func allowedCORSOrigins() []string {
	// Public origins are always allowed. Local dev origins are included only
	// outside release mode because GIN_MODE=release is the real deployment mode
	// and localhost origins must not be trusted there by default.
	origins := []string{
		"https://talesmud.io",
		"https://www.talesmud.io",
	}
	if gin.Mode() != gin.ReleaseMode {
		origins = append(origins,
			"http://localhost:5000",
			"http://127.0.0.1:5000",
			"http://localhost:5173",
			"http://127.0.0.1:5173",
			"http://localhost:8010",
			"http://127.0.0.1:8010",
		)
	}

	for _, origin := range strings.Split(os.Getenv("CORS_ALLOWED_ORIGINS"), ",") {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			origins = append(origins, origin)
		}
	}

	return origins
}

// httpTimeouts groups the HTTP server timeouts. Defaults are chosen to keep
// slowloris and idle-connection resource exhaustion bounded without cutting
// off legitimate slow clients. WebSocket connections are hijacked by
// gorilla/websocket, which clears the deadlines, so WriteTimeout does not
// terminate an established MUD session.
type httpTimeouts struct {
	ReadHeader time.Duration
	Read       time.Duration
	Write      time.Duration
	Idle       time.Duration
}

// envDuration reads a duration from the environment. It accepts Go duration
// syntax ("5s", "1m30s") as well as a bare number of seconds ("5"). Empty or
// invalid values fall back to def.
func envDuration(key string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return def
}

// httpTimeoutConfig resolves the HTTP server timeouts, overridable via env.
func httpTimeoutConfig() httpTimeouts {
	return httpTimeouts{
		ReadHeader: envDuration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second),
		Read:       envDuration("HTTP_READ_TIMEOUT", 15*time.Second),
		Write:      envDuration("HTTP_WRITE_TIMEOUT", 30*time.Second),
		Idle:       envDuration("HTTP_IDLE_TIMEOUT", 60*time.Second),
	}
}

// newHTTPServer builds the HTTP server with explicit timeouts. Exposed as a
// helper so tests can assert the configured values.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	t := httpTimeoutConfig()
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: t.ReadHeader,
		ReadTimeout:       t.Read,
		WriteTimeout:      t.Write,
		IdleTimeout:       t.Idle,
	}
}

// NewApp returns an application instance
// this is the primary stateless server providing an API interface
func NewApp() App {
	classkit.LoadWorld()
	path := strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	if path == "" {
		path = "talesmud.db"
	}
	client, err := dbsqlite.Open(path)
	if err != nil {
		log.WithError(err).Fatal("Failed to open SQLite database")
	}
	repos := repository.NewSQLiteFactory(client)

	r := gin.New()
	if err := r.SetTrustedProxies(gamemode.TrustedProxies()); err != nil {
		log.WithError(err).Fatal("Invalid trusted proxy list")
	}
	r.Use(gin.LoggerWithFormatter(func(param gin.LogFormatterParams) string {
		path := util.RedactAccessToken(param.Path)
		return fmt.Sprintf("[GIN] %s | %3d | %13v | %15s | %-7s %s\n",
			param.TimeStamp.Format("2006/01/02 - 15:04:05"),
			param.StatusCode,
			param.Latency,
			param.ClientIP,
			param.Method,
			path,
		)
	}))
	r.Use(gin.Recovery())
	r.Use(SecurityHeadersMiddleware())

	scriptRunner := runner.NewMultiRunner()
	facade := service.NewFacade(repos, scriptRunner)
	mudSrv := mud.New(facade, allowedCORSOrigins())
	scriptRunner.SetServices(facade, mudSrv.GameCtrl())
	if !gamemode.RulesetFromConfig() {
		if err := ruleset.LoadDefault(); err != nil {
			log.WithError(err).Warn("Ruleset file failed to load; using built-in defaults")
		}
	}
	if err := ruleset.ApplyActiveImport("import"); err != nil {
		log.WithError(err).Fatal("Content pack ruleset overlay failed")
	}
	if store, err := resources.New(client.DB()); err != nil {
		log.WithError(err).Warn("Refilling resource store unavailable")
	} else {
		store.Configure(ruleset.ResourceAllowances())
		mudSrv.SetResourceStore(store)
		scriptRunner.SetResourceStore(store)
	}

	application := &app{
		Router:        r,
		Facade:        facade,
		mud:           mudSrv,
		tickets:       NewTicketStore(),
		contentHealth: repos.ContentHealth(),
		db:            client,
		sshAPI:        handler.NewSSHAPI(),
	}
	if gamemode.LocalAuth() {
		secret, err := authlocal.ResolveSecret(gamemode.Current())
		if err != nil {
			log.WithError(err).Fatal("Failed to load local session secret")
		}
		mailer := authlocal.OutboxMailer{Path: gamemode.Current().OutboxPath}
		application.localAuth = authlocal.New(client.DB(), facade.UsersService(), secret, mailer)
		application.resetByMail = mailer.DeliversExternally()
		UseLocalAuth(application.localAuth)
		log.WithFields(log.Fields{
			"outbox":    gamemode.Current().OutboxPath,
			"resetMail": application.resetByMail,
		}).Info("Local auth enabled")
	}
	application.initDeviceLogin()
	return application
}

// initDeviceLogin leaves Door unchanged. Classic HTTP and SSH share one store,
// including when the SSH listener or SSH device lobby is disabled.
func (app *app) initDeviceLogin() {
	if gamemode.ANSI() {
		return
	}
	secret, err := authlocal.ResolveSecret(gamemode.Current())
	if err != nil {
		log.WithError(err).Fatal("Failed to load server session secret")
	}
	cfg := gamemode.SSH().Device
	app.sessions = authsession.New(secret, app.Facade.UsersService())
	app.devices = devicecode.New(devicePolicy(cfg))
	app.deviceAPI = &handler.DeviceAPI{Devices: app.devices, ActivateURL: cfg.ActivateURL, Issue: app.sessions.Issue}
	app.sshAPI.Set(handler.SSHSettings{Devices: app.devices, ActivateURL: cfg.ActivateURL, DeviceEnabled: true})
}

func devicePolicy(cfg gamemode.SSHDeviceConfig) devicecode.Config {
	return devicecode.Config{
		TTL: cfg.TTL.Duration(), MaxPendingPerIP: cfg.MaxPendingPerIP, MaxPending: cfg.MaxPending,
		PerUser: cfg.LookupsPerUserPer10m, PerIP: cfg.LookupsPerIPPer10m, Window: 10 * time.Minute,
	}
}

// SetupRoutes ... Configures the routes
func (app *app) setupRoutes() {

	r := app.Router

	csh := &handler.CharactersHandler{
		Service: app.Facade.CharactersService(),
	}
	characterMap := &handler.CharacterMapHandler{
		Characters: app.Facade.CharactersService(),
		Rooms:      app.Facade.RoomsService(),
		NPCs:       app.Facade.NPCsService(),
	}

	clans := &handler.ClansHandler{
		Service:    app.Facade.ClansService(),
		Characters: app.Facade.CharactersService(),
	}

	dms := &handler.DMsHandler{
		Service:    app.Facade.DMService(),
		Characters: app.Facade.CharactersService(),
	}

	dungeons := &handler.DungeonsHandler{
		Service: app.Facade.DungeonsService(),
	}

	npcTemplates := &handler.NPCTemplatesHandler{
		Service: app.Facade.NPCTemplatesService(),
	}

	usr := &handler.UsersHandler{
		Service: app.Facade.UsersService(),
	}

	rooms := &handler.RoomsHandler{
		Service: app.Facade.RoomsService(),
		Facade:  app.Facade,
	}

	items := &handler.ItemsHandler{
		Service: app.Facade.ItemsService(),
		Facade:  app.Facade,
	}

	scripts := &handler.ScriptsHandler{
		Service: app.Facade.ScriptsService(),
		Runner:  app.Facade.Runner(),
		Facade:  app.Facade,
	}

	npcs := &handler.NPCsHandler{
		Service: app.Facade.NPCsService(),
		Facade:  app.Facade,
	}

	npcSpawners := &handler.NPCSpawnersHandler{
		Service: app.Facade.NPCSpawnersService(),
		Facade:  app.Facade,
	}

	dialogs := &handler.DialogsHandler{
		Service: app.Facade.DialogsService(),
		Facade:  app.Facade,
	}

	charTemplates := &handler.CharacterTemplatesHandler{
		Repo:      app.Facade.CharacterTemplatesRepo(),
		ItemsRepo: app.Facade.ItemsService(),
	}

	lootTables := &handler.LootTablesHandler{
		Service: app.Facade.LootTablesService(),
		Facade:  app.Facade,
	}

	questsHandler := &handler.QuestsHandler{
		Service:           app.Facade.QuestsService(),
		CharactersService: app.Facade.CharactersService(),
		Facade:            app.Facade,
	}

	skillsHandler := &handler.SkillsHandler{
		Service: app.Facade.SkillsService(),
	}

	classesHandler := &handler.ClassesHandler{}

	llmRT := buildLLMRuntime(app.Facade)

	generate := &handler.GenerateHandler{
		LLMClient: llmRT.pipeline.Client(),
		Pipeline:  llmRT.pipeline,
		Registry:  llmRT.registry,
	}

	llmHandler := &handler.LLMHandler{
		Pipeline:      llmRT.pipeline,
		Registry:      llmRT.registry,
		QuestGen:      llmRT.questgen,
		NPCGen:        llmRT.npcgen,
		DialogGen:     llmRT.dialoggen,
		RoomsService:  app.Facade.RoomsService(),
		QuestsService: app.Facade.QuestsService(),
		NPCService:    app.Facade.NPCTemplatesService(),
	}

	backgroundsPath := strings.TrimSpace(os.Getenv("BACKGROUNDS_PATH"))
	if backgroundsPath == "" {
		backgroundsPath = "./uploads/backgrounds"
	}
	backgrounds := &handler.BackgroundsHandler{
		BasePath: backgroundsPath,
	}

	exp := &handler.ExportHandler{
		RoomsService:      app.Facade.RoomsService(),
		CharactersService: app.Facade.CharactersService(),
		UserService:       app.Facade.UsersService(),
		ItemsService:      app.Facade.ItemsService(),
		ScriptService:     app.Facade.ScriptsService(),
		NPCsService:       app.Facade.NPCsService(),
		DialogsService:    app.Facade.DialogsService(),
		PartiesService:    app.Facade.PartiesService(),
		AuditService:      app.Facade.AuditService(),
	}

	worldRenderer := &handler.WorldRendererHandler{
		RoomsService: app.Facade.RoomsService(),
	}
	worldValidation := &handler.WorldValidationHandler{
		Service: service.NewWorldValidationService(app.Facade),
	}

	serverSettings := &handler.ServerSettingsHandler{
		Service: app.Facade.ServerSettingsService(),
	}

	app.userMgmt = &handler.UserManagementHandler{
		Service:      app.Facade.UsersService(),
		AuditService: app.Facade.AuditService(),
	}
	userMgmt := app.userMgmt

	guestStats := &handler.GuestStatsHandler{
		StatsService: app.Facade.GuestStatsService(),
		GuestService: app.Facade.GuestService(),
	}

	validationHandler := &handler.ValidationHandler{
		Facade: app.Facade,
	}
	healthHandler := &handler.HealthHandler{
		Facade: app.Facade,
		Health: app.contentHealth,
	}
	searchHandler := &handler.SearchHandler{Facade: app.Facade}

	r.GET("/health", func(c *gin.Context) {
		c.String(http.StatusOK, "API is up and running")
	})

	// admin endpoints (basic auth for export/import)
	authorized := r.Group("/admin/", adminAuthMiddleware())
	{
		authorized.GET("export", exp.Export)
		authorized.POST("import", exp.Import)
	}

	// Protected API routes (JWT auth required)
	protected := r.Group("/api/")
	protected.Use(AuthMiddleware(app.Facade, app.sessions))
	{
		// Player-level routes (any authenticated user)
		if app.localAuth != nil {
			localAuth := &handler.LocalAuthHandler{Auth: app.localAuth}
			protected.GET("auth/me", localAuth.Me)
		}
		if app.sshAPI != nil {
			protected.GET("ssh/keys", app.sshAPI.ListKeys)
			protected.POST("ssh/keys", app.sshAPI.AddKey)
			protected.DELETE("ssh/keys/:id", app.sshAPI.DeleteKey)
			protected.POST("ssh/device/lookup", app.sshAPI.Lookup)
			protected.POST("ssh/device/confirm", app.sshAPI.Confirm)
			protected.POST("ssh/device/deny", app.sshAPI.Deny)
		}

		// Characters
		protected.POST("ws-ticket", app.tickets.IssueWSTicket)
		protected.GET("characters", csh.GetCharacters)
		protected.GET("my-characters", csh.GetMyCharacters)
		protected.GET("characters/:id", csh.GetCharacterByID)
		protected.GET("characters/:id/map", characterMap.GetCharacterMap)
		protected.DELETE("characters/:id", csh.DeleteCharacterByID)
		protected.PUT("characters/:id", csh.UpdateCharacterByID)
		protected.POST("newcharacter", csh.CreateNewCharacter)

		// AI-powered generation
		protected.POST("generate/character", generate.GenerateCharacter)

		// Player character templates remain available for character creation.
		protected.GET("character-templates", charTemplates.GetCharacterTemplates)
		protected.GET("character-templates/:id", charTemplates.GetCharacterTemplateByID)
		protected.GET("character-templates/presets", charTemplates.GetCharacterTemplatePresets)
		protected.GET("quest-progress/:characterId", questsHandler.GetQuestLog)
		protected.POST("quest-progress/:characterId/accept/:questId", questsHandler.AcceptQuest)
		protected.POST("quest-progress/:characterId/abandon/:questId", questsHandler.AbandonQuest)
		protected.POST("quest-progress/:characterId/complete/:questId", questsHandler.CompleteQuest)

		// User profile (any authenticated user can view/edit own profile)
		protected.GET("user", usr.GetUser)
		protected.PUT("user", usr.UpdateUser)

		// Social: clans and direct messages (any authenticated user).
		protected.GET("clans/mine", clans.GetMine)
		protected.POST("clans", clans.Create)
		protected.POST("clans/:id/invite", clans.Invite)
		protected.POST("clans/invites/:inviteId/accept", clans.AcceptInvite)
		protected.POST("clans/invites/:inviteId/decline", clans.DeclineInvite)
		protected.POST("clans/:id/kick", clans.Kick)
		protected.POST("clans/:id/rank", clans.ChangeRank)
		protected.POST("clans/:id/deposit", clans.Deposit)
		protected.POST("clans/:id/withdraw", clans.Withdraw)
		protected.POST("clans/:id/disband", clans.Disband)

		protected.GET("dm/channels", dms.GetChannels)
		protected.POST("dm/channels", dms.CreateChannel)
		protected.GET("dm/channels/:channelId/messages", dms.GetMessages)
		protected.POST("dm/channels/:channelId/messages", dms.SendMessage)
		protected.POST("dm/channels/:channelId/read", dms.MarkRead)

		// Dungeon builder definitions (FASE 5.1): reads for any authenticated
		// user; writes are creator-gated below.
		protected.GET("dungeons", dungeons.List)
		protected.GET("dungeons/:id", dungeons.Get)

		// NPC/mob templates (FASE 5.3): reads for any authenticated user;
		// writes are creator-gated below. Distinct from the runtime NPC store
		// on /api/npcs and the legacy /api/npcs/templates alias.
		protected.GET("npc-templates", npcTemplates.List)
		protected.GET("npc-templates/:id", npcTemplates.Get)

		// Creator-level routes (creator or admin role required)
		var liveGame *game.Game
		if ctrl := app.mud.GameCtrl(); ctrl != nil {
			liveGame, _ = ctrl.(*game.Game)
		}
		healthHandler.Game = liveGame
		serverStatus := &handler.ServerStatusHandler{
			Facade:       app.Facade,
			Game:         liveGame,
			GuestService: app.Facade.GuestService(),
			AuditService: app.Facade.AuditService(),
		}
		llmRT.installDMNarrator(liveGame, app.Facade)
		llmRT.installDMDecision(liveGame, app.Facade)
		llmRT.installContextualQuestProvider(liveGame, app.Facade)
		llmRT.installNPCDialogueProvider(liveGame, app.Facade)
		if liveGame != nil {
			npcTemplates.Spawner = liveGame.SpawnNPCTemplate
			dungeons.Spawner = func(def *dungeonent.DungeonDefinition) (*handler.DungeonSpawnResultDTO, error) {
				var result *handler.DungeonSpawnResultDTO
				var spawnErr error
				if err := liveGame.Call(func() {
					spawned, err := liveGame.SpawnDungeon(def)
					if err != nil {
						spawnErr = err
						return
					}
					result = &handler.DungeonSpawnResultDTO{
						InstanceID:  spawned.InstanceID,
						EntryRoomID: spawned.EntryRoomID,
						RoomIDs:     spawned.RoomIDs,
						ExpiresAt:   spawned.ExpiresAt,
					}
				}); err != nil {
					return nil, err
				}
				return result, spawnErr
			}
		}
		creator := protected.Group("")
		creator.Use(CreatorMiddleware())
		creator.Use(handler.AuditWrites(app.Facade.AuditService()))
		{
			// World definitions and raw character creation require a creator role.
			creator.POST("characters", csh.PostCharacter)
			creator.GET("rooms", rooms.GetRooms)
			creator.GET("rooms-vh", rooms.GetRoomValueHelp)
			creator.GET("rooms/:id", rooms.GetRoomByID)
			creator.GET("items", items.GetItems)
			creator.GET("items/:id", items.GetItemByID)
			creator.GET("scripts", scripts.GetScripts)
			creator.GET("script-types", scripts.GetScriptTypes)
			creator.GET("world/graph", worldRenderer.RenderGraphData)
			creator.GET("world/rooms-minimal", worldRenderer.GetMinimalRooms)
			creator.GET("balance/enemy-scaling", handler.GetEnemyScaling)
			creator.GET("npcs", npcs.GetNPCs)
			creator.GET("npcs/templates", npcs.GetNPCTemplates)
			creator.GET("npcs/:id", npcs.GetNPCByID)
			creator.GET("spawners", npcSpawners.GetSpawners)
			creator.GET("spawners/:id", npcSpawners.GetSpawnerByID)
			creator.GET("dialogs", dialogs.GetDialogs)
			creator.GET("dialogs/:id", dialogs.GetDialogByID)
			creator.GET("loottables", lootTables.GetLootTables)
			creator.GET("loottables/:id", lootTables.GetLootTableByID)
			creator.GET("backgrounds", backgrounds.ListBackgrounds)
			creator.GET("settings", serverSettings.GetServerSettings)
			creator.GET("quests", questsHandler.GetQuests)
			creator.GET("quests/:id", questsHandler.GetQuestByID)
			creator.GET("skills", skillsHandler.GetSkills)
			creator.GET("skills/:id", skillsHandler.GetSkillByID)

			// Class definitions (FASE 5.2). GET /api/classes stays on the public
			// route below; it serves the full editor DTO when a creator token is
			// present. The detail route is creator-gated.
			creator.GET("classes/:id", classesHandler.GetClassByID)

			// Rooms
			creator.GET("rooms/:id/inspect", rooms.InspectRoom)
			creator.POST("rooms", rooms.PostRoom)
			creator.PUT("rooms/:id", rooms.PutRoom)
			creator.DELETE("rooms/:id", rooms.DeleteRoom)
			creator.PUT("world/rooms-coords", worldRenderer.BatchUpdateCoords)
			creator.GET("world/validation", worldValidation.GetWorldValidation)

			// Creator quality diagnostics
			creator.GET("diagnostics/world", validationHandler.WorldDiagnostics)
			creator.GET("world/reachability", healthHandler.Reachability)
			creator.GET("world/overlays", healthHandler.Overlays)
			creator.GET("search", searchHandler.Search)
			creator.GET("refs/:type/:id", searchHandler.Refs)
			creator.GET("health", healthHandler.Get)
			creator.PUT("health/mute", healthHandler.Mute)
			creator.GET("health/drift", healthHandler.Drift)
			creator.GET("health/drift/export", healthHandler.Export)
			creator.POST("validate/:entityType", validationHandler.ValidateEntity)
			creator.POST("preview/dialog", validationHandler.PreviewDialog)
			creator.POST("preview/quest", validationHandler.PreviewQuest)
			creator.POST("preview/room", validationHandler.PreviewRoom)
			creator.POST("preview/merchant", validationHandler.PreviewMerchant)

			// Items
			creator.POST("items", items.PostItem)
			creator.PUT("items/:id", items.UpdateItemByID)
			creator.DELETE("items/:id", items.DeleteItemByID)
			creator.POST("items/from-template/:templateId", items.CreateInstanceFromTemplate)

			// Scripts
			creator.POST("scripts", scripts.PostScript)
			creator.PUT("scripts/:id", scripts.PutScript)
			creator.DELETE("scripts/:id", scripts.DeleteScript)
			creator.POST("run-script/:id", scripts.ExecuteScript)

			// NPCs
			creator.GET("npcs/:id/inspect", npcs.InspectNPC)
			creator.POST("npcs", npcs.PostNPC)
			creator.PUT("npcs/:id", npcs.UpdateNPCByID)
			creator.DELETE("npcs/:id", npcs.DeleteNPCByID)
			creator.POST("npcs/:id/spawn", npcs.SpawnNPC)

			// NPC Spawners
			creator.POST("spawners", npcSpawners.PostSpawner)
			creator.PUT("spawners/:id", npcSpawners.UpdateSpawnerByID)
			creator.DELETE("spawners/:id", npcSpawners.DeleteSpawnerByID)

			// Dialogs
			creator.POST("dialogs", dialogs.PostDialog)
			creator.PUT("dialogs/:id", dialogs.UpdateDialogByID)
			creator.DELETE("dialogs/:id", dialogs.DeleteDialogByID)

			// Character Templates
			creator.POST("character-templates", charTemplates.PostCharacterTemplate)
			creator.PUT("character-templates/:id", charTemplates.UpdateCharacterTemplateByID)
			creator.DELETE("character-templates/:id", charTemplates.DeleteCharacterTemplateByID)
			creator.POST("character-templates/seed", charTemplates.SeedCharacterTemplates)

			// Loot Tables
			creator.POST("loottables", lootTables.PostLootTable)
			creator.PUT("loottables/:id", lootTables.UpdateLootTableByID)
			creator.DELETE("loottables/:id", lootTables.DeleteLootTableByID)
			creator.POST("loottables/:id/roll", lootTables.RollLootTable)

			// Quests
			creator.GET("quests/:id/debug", questsHandler.DebugQuest)
			creator.POST("quests", questsHandler.PostQuest)
			creator.PUT("quests/:id", questsHandler.UpdateQuestByID)
			creator.DELETE("quests/:id", questsHandler.DeleteQuestByID)

			// Skills. "Spells" is an alias of the same definition store.
			creator.POST("skills", skillsHandler.PostSkill)
			creator.PUT("skills/:id", skillsHandler.UpdateSkillByID)
			creator.DELETE("skills/:id", skillsHandler.DeleteSkillByID)
			creator.GET("spells", skillsHandler.GetSkills)
			creator.GET("spells/:id", skillsHandler.GetSkillByID)
			creator.POST("spells", skillsHandler.PostSkill)
			creator.PUT("spells/:id", skillsHandler.UpdateSkillByID)
			creator.DELETE("spells/:id", skillsHandler.DeleteSkillByID)

			// Class definitions (FASE 5.2)
			creator.POST("classes", classesHandler.Create)
			creator.PUT("classes/:id", classesHandler.Update)
			creator.DELETE("classes/:id", classesHandler.Delete)
			creator.POST("classes/:id/duplicate", classesHandler.Duplicate)

			// Dungeon builder (FASE 5.1)
			creator.POST("dungeons", dungeons.Create)
			creator.PUT("dungeons/:id", dungeons.Update)
			creator.DELETE("dungeons/:id", dungeons.Delete)
			creator.POST("dungeons/:id/spawn", dungeons.Spawn)

			// NPC/mob templates (FASE 5.3)
			creator.POST("npc-templates", npcTemplates.Create)
			creator.PUT("npc-templates/:id", npcTemplates.Update)
			creator.DELETE("npc-templates/:id", npcTemplates.Delete)
			creator.POST("npc-templates/:id/spawn", npcTemplates.Spawn)

			// Backgrounds
			creator.POST("backgrounds/upload", backgrounds.UploadBackground)
			creator.DELETE("backgrounds/:filename", backgrounds.DeleteBackground)

			// Server Settings
			creator.PUT("settings", serverSettings.UpdateServerSettings)

			// LLM-assisted authoring (creator-only). Quest generation is a
			// dry run unless the request sets commit=true.
			creator.POST("creator/llm/quests/generate", llmHandler.GenerateQuests)
			creator.POST("creator/llm/quests/contextual", llmHandler.GenerateContextualQuest)
			creator.POST("creator/llm/npcs/generate", llmHandler.GenerateNPC)
			creator.POST("creator/llm/dialogs/generate", llmHandler.GenerateDialog)
			creator.POST("creator/llm/rooms/:id/description", llmHandler.GenerateRoomDescription)
			creator.GET("creator/llm/prompts", llmHandler.ListPrompts)
			creator.POST("creator/llm/prompts", llmHandler.SavePrompt)
			creator.POST("creator/llm/prompts/:id/test", llmHandler.TestPrompt)

			// Live world and the change log. Character inventories stay on the admin routes below.
			creator.GET("audit", handler.ListAudit(app.Facade.AuditService()))
			creator.GET("live/npcs", handler.LiveNPCs(liveGame))
			creator.GET("live/instances", handler.LiveInstances(liveGame))
		}

		// Frequency preview. Creator-gated, and off AuditWrites so it does not
		// record a row or drop the search index. It does not write loot.
		preview := protected.Group("")
		preview.Use(CreatorMiddleware())
		preview.POST("loot-tables/:id/roll", lootTables.RollLootPreview)

		// Character inventories, quest logs, live ops, and undo are admin-only.
		liveAdmin := protected.Group("")
		liveAdmin.Use(AdminMiddleware())
		{
			liveAdmin.GET("live/characters", handler.LiveCharacters(liveGame))
			liveAdmin.GET("live/characters/:id", handler.LiveCharacterDetail(liveGame))
			liveAdmin.POST("audit/:id/undo", handler.UndoAudit(liveGame, app.Facade.AuditService()))
			liveAdmin.POST("ops/:action", handler.OpsAction(liveGame, app.Facade.AuditService()))
		}

		// Admin-level routes (admin role required)
		adminAPI := protected.Group("admin/")
		adminAPI.Use(AdminMiddleware())
		{
			adminAPI.GET("users", userMgmt.GetAllUsers)
			adminAPI.PUT("users/:id/role", userMgmt.UpdateUserRole)
			adminAPI.POST("users/:id/ban", userMgmt.BanUser)
			adminAPI.POST("users/:id/unban", userMgmt.UnbanUser)
			adminAPI.DELETE("users/:id", userMgmt.DeleteUser)

			// Guest session analytics
			adminAPI.GET("stats/guests", guestStats.GetSummary)
			adminAPI.GET("stats/guests/daily", guestStats.GetDailyStats)

			// LLM provider status and counters (admin-only).
			adminAPI.GET("llm/status", llmHandler.Status)
			adminAPI.GET("llm/stats", llmHandler.Stats)

			// Server runtime metrics and audited world-index reload (admin-only).
			adminAPI.GET("server/metrics", serverStatus.Metrics)
			adminAPI.POST("server/reload-world", serverStatus.ReloadWorld)
		}
	}

	public := r.Group("/api/")
	{
		// Serve background images (public, no auth required)
		public.GET("backgrounds/:filename", backgrounds.ServeBackground)

		portraitsPath := os.Getenv("PORTRAITS_PATH")
		if portraitsPath == "" {
			portraitsPath = "./uploads/portraits"
		}
		portraitsHandler := &handler.BackgroundsHandler{BasePath: portraitsPath}
		public.GET("portraits/:filename", portraitsHandler.ServeBackground)

		itemsPath := os.Getenv("ITEM_ART_PATH")
		if itemsPath == "" {
			itemsPath = "./uploads/items"
		}
		itemsHandler := &handler.BackgroundsHandler{BasePath: itemsPath}
		public.GET("item-art/:filename", itemsHandler.ServeBackground)
		public.HEAD("item-art/:filename", itemsHandler.ServeBackground)

		// Terrain art shares the embedded play assets; no upload or disk configuration.
		public.GET("map-tiles/:filename", handler.MapTiles(webuiplay.FS()))
		public.HEAD("map-tiles/:filename", handler.MapTiles(webuiplay.FS()))

		// Legacy endpoint for old character creation flow (returns hardcoded templates)
		public.GET("templates/characters", csh.GetCharacterTemplates)
		public.GET("classes", optionalAuth(app.Facade, app.sessions), classesHandler.Catalog)
		public.GET("item-slots", items.GetItemSlots)
		public.GET("item-qualities", items.GetItemQualities)
		public.GET("item-types", items.GetItemTypes)
		public.GET("item-subtypes", items.GetItemSubTypes)

		public.GET("room-of-the-day", rooms.GetRoomOfTheDay)

		// Public server info (no auth, used by MUD client)
		public.GET("server-info", serverSettings.GetServerInfo)
		public.GET("ssh/info", handler.SSHInfo(app.sshPublicInfo))
		if app.deviceAPI != nil {
			public.POST("device/start", app.deviceAPI.Start)
			public.POST("device/poll", app.deviceAPI.Poll)
		}

		// Guest session creation (public, no auth required)
		guest := &handler.GuestHandler{
			GuestService: app.Facade.GuestService(),
		}
		public.POST("guest", guest.CreateGuestSession)

		if app.localAuth != nil {
			localAuth := &handler.LocalAuthHandler{Auth: app.localAuth}
			public.POST("auth/register", localAuth.Register)
			public.POST("auth/login", localAuth.Login)
			if app.resetByMail {
				public.POST("auth/forgot", localAuth.Forgot)
				public.POST("auth/reset", localAuth.Reset)
			}
		}
	}

	// Start MUD Server
	app.mud.Run()

	// Start guest cleanup loop (removes expired guest accounts every 5 minutes)
	app.Facade.GuestService().StartCleanupLoop()

	ws := r.Group("/ws")
	ws.Use(WSAuthMiddleware(app.Facade, app.tickets, app.sessions))
	ws.GET("", app.mud.HandleConnections)

	// Serve mud-client (game client) at /play
	r.GET("/activate", handler.Activate(gamemode.LocalAuth()))
	r.Use(SPAMiddleware("/play", webuiplay.FS(), webuiplay.IndexFile))

	if gamemode.ANSI() {
		if st, err := os.Stat("public/door"); err == nil && st.IsDir() {
			dir := "public/door"
			r.GET("/door", func(c *gin.Context) {
				c.Redirect(http.StatusFound, "/door/")
			})
			r.GET("/door/*filepath", func(c *gin.Context) {
				serveDoor(c, dir)
			})
		}
		r.GET("/api/door/config", func(c *gin.Context) {
			title, subtitle, tokenKey := gamemode.ClientPage()
			c.JSON(http.StatusOK, gin.H{
				"title":         title,
				"subtitle":      subtitle,
				"tokenKey":      tokenKey,
				"forgotEnabled": app.resetByMail,
			})
		})
		r.GET("/", func(c *gin.Context) {
			c.Redirect(http.StatusFound, "/door/")
		})
		return
	}

	// Optional landing page from OS filesystem
	landingPath := strings.TrimSpace(os.Getenv("LANDING_PATH"))
	cwd, _ := os.Getwd()
	log.WithFields(log.Fields{
		"LANDING_PATH": landingPath,
		"cwd":          cwd,
	}).Info("Landing page configuration")
	r.Use(LandingMiddleware(landingPath))

	// Serve main app at /
	r.Use(SPAMiddleware("/", webui.FS(), webui.IndexFile))

}

// Run ... starts the server
func (app *app) sshPublicInfo() any {
	if app == nil || app.ssh == nil {
		return gin.H{"enabled": false}
	}
	info := app.ssh.PublicInfo()
	if !info.Enabled {
		return gin.H{"enabled": false}
	}
	return info
}

func (app *app) startSSH() {
	cfg := gamemode.SSH()
	if !cfg.Enabled {
		log.Info("ssh disabled")
		return
	}
	var keys *sshkeys.Store
	var pending *sshkeys.Pending
	if cfg.Keys.Enabled {
		if app.db == nil {
			log.Fatal("ssh keys enabled but database is missing")
		}
		store, err := sshkeys.Open(app.db.DB())
		if err != nil {
			log.WithError(err).Fatal("ssh keys store")
		}
		keys = store
		pending = sshkeys.NewPending(10 * time.Minute)
	}
	devices := app.devices
	if devices == nil && cfg.Device.Enabled {
		devices = devicecode.New(devicePolicy(cfg.Device))
	}
	if app.sshAPI != nil {
		app.sshAPI.Set(handler.SSHSettings{
			Keys:          keys,
			Devices:       devices,
			ActivateURL:   cfg.Device.ActivateURL,
			KeysEnabled:   cfg.Keys.Enabled,
			DeviceEnabled: cfg.Device.Enabled || app.deviceAPI != nil,
			WebManage:     cfg.Keys.WebManageOn(),
			MaxKeys:       cfg.Keys.MaxPerAccount,
		})
	}
	gate, err := sshgate.Listen(cfg, sshgate.Deps{
		Mud:     app.mud,
		Guests:  app.Facade.GuestService(),
		Users:   app.Facade.UsersService(),
		Door:    gamemode.ANSI(),
		Keys:    keys,
		Pending: pending,
		Devices: devices,
	})
	if err != nil {
		log.WithError(err).Fatal("ssh listener failed")
	}
	app.ssh = gate
	if app.userMgmt != nil {
		app.userMgmt.OnBan = gate.CloseUser
	}
	if app.sshAPI != nil {
		app.sshAPI.SetKeyDrop(gate.CloseFingerprint)
	}
}

func (app *app) Run() {

	app.setupRoutes()
	app.startSSH()

	// read port from env file
	port := os.Getenv("PORT")

	// setup CORS handler
	corsHandler := handlers.CORS(
		handlers.AllowedHeaders([]string{"X-Requested-With", "Content-Type", "Authorization"}),
		handlers.AllowedMethods([]string{"GET", "POST", "PUT", "HEAD", "DELETE", "OPTIONS"}),
		handlers.AllowedOrigins(allowedCORSOrigins()))(app.Router)

	server := newHTTPServer(fmt.Sprintf("0.0.0.0:%v", port), corsHandler)

	// Serve until ListenAndServe fails or a shutdown signal arrives.
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	log.WithField("PORT", port).Info(fmt.Sprintf("TalesMUD Server is running, listening on port %v", port))

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(shutdown)

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.WithError(err).Fatal("TalesMUD Server stopped unexpectedly")
		}
	case sig := <-shutdown:
		log.WithField("signal", sig.String()).Info("Shutting down TalesMUD Server")
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.WithError(err).Error("Graceful shutdown failed")
		}
	}
}
