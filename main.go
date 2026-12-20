package main

import (
	"context"
	"cuento-backend/config"
	"cuento-backend/src/Controllers"
	"cuento-backend/src/EventHandlers"
	"cuento-backend/src/Events"
	"cuento-backend/src/Features"
	"cuento-backend/src/Logging"
	"cuento-backend/src/MCP"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Router"
	"cuento-backend/src/Services"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "recount-totals" {
		// Maintenance command for the CLI: recount the forum totals and exit without starting the server.
		if err := Services.RecountTotalsCommand(config.LoadDBConfig(), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := Logging.Init(Logging.DefaultDir); err != nil {
		panic(err.Error())
	}
	Logging.StartRetention(Logging.DefaultDir)
	// Gin's route listing and debug notes stay out of the log; its warnings go to it.
	gin.DefaultWriter = io.Discard
	gin.DefaultErrorWriter = log.Writer()

	if err := Services.InitSites(); err != nil {
		panic(err.Error())
	}
	Services.InitSonic()
	if err := Services.InitI18n("locales"); err != nil {
		panic("failed to load i18n bundles: " + err.Error())
	}
	EventHandlers.RegisterEventHandlers()

	// Start health monitor (RAM stats every 30s, one log file per day, 30-day retention)
	Services.InitHealthMonitor()
	// Disk usage by owner, measured every 15 minutes
	Services.StartDiskUsageMonitor()

	for _, site := range Services.AllSites() {
		startSite(site)
	}

	// Start MCP Server
	go func() {
		if err := MCP.StartMCPServer(":8081"); err != nil {
			Logging.Errorf("", "MCP server stopped: %v", err)
		}
	}()

	startActivityCleanup()

	r := gin.New()
	r.Use(Middlewares.RecoveryMiddleware())
	if err := r.SetTrustedProxies(Middlewares.TrustedProxies()); err != nil {
		panic("invalid TRUSTED_PROXIES: " + err.Error())
	}
	config := cors.DefaultConfig()
	config.AllowAllOrigins = true
	config.AllowHeaders = []string{"Origin", "Content-Length", "Content-Type", "Authorization", "X-Screen-Resolution", "Sec-CH-UA", "X-Color-Depth"}
	r.Use(cors.New(config))
	r.Use(Middlewares.Registered()...)

	// Apply error middleware globally
	r.Use(Middlewares.ErrorMiddleware())
	r.Use(Middlewares.FeatureFlagsMiddleware())
	r.Use(Middlewares.GuestTrackingMiddleware())

	// Public routes
	publicRouter := Router.NewCustomRouter(r.Group("/"))

	publicRouter.GET("/episode/:id/warnings/:locale", "Get warnings for an episode filtered by locale", func(c *gin.Context) {
		Controllers.GetEpisodeWarnings(c, Services.SiteFrom(c).DB)
	})

	// User routes (Public)
	publicRouter.GET("/frontend-templates/runtime.js", "Published custom component templates as a script for the frontend", func(c *gin.Context) {
		Controllers.GetRuntimeTemplatesScript(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/search/buckets", "Get list of available search buckets", func(c *gin.Context) {
		Controllers.GetSonicBuckets(c)
	})
	publicRouter.POST("/register", "Register a new user account", func(c *gin.Context) {
		Controllers.Register(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/login", "Login with user credentials", func(c *gin.Context) {
		Controllers.Login(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/refresh", "Refresh access token", func(c *gin.Context) {
		Controllers.RefreshToken(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/currency/settings", "Get currency settings", func(c *gin.Context) {
		Features.GetCurrencySettingsHandler(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/board/info", "Get board information", func(c *gin.Context) {
		Controllers.GetBoard(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/panel/:key/content", "Get rendered panel content by key", func(c *gin.Context) {
		Controllers.GetPanelContentByName(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/widget/:id/render", "Render a widget by ID", func(c *gin.Context) {
		Controllers.RenderWidget(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/entity/fields/:entity_type", "Get field names for an entity type", func(c *gin.Context) {
		Controllers.GetEntityFields(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/user/list", "Get list of users and their active characters (archived users with ?include_archived=true)", func(c *gin.Context) {
		Controllers.GetUserList(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/absent-users", "Get currently absent users with their return date", func(c *gin.Context) {
		Controllers.GetAbsentUsers(c, Services.SiteFrom(c).DB)
	})

	publicRouter.GET("/user/recent", "Get users active in the past 24 hours", func(c *gin.Context) {
		Controllers.GetRecentActiveUsers(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/character/recent", "Get characters of users active in the past 24 hours", func(c *gin.Context) {
		Controllers.GetRecentActiveCharacters(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/user/autocomplete/:term", "Get users matching search term", func(c *gin.Context) {
		Controllers.UserAutocomplete(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/recovery", "Retrieve private key by recovery code hash", func(c *gin.Context) {
		Controllers.Recovery(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/update-password", "Update user password via recovery flow", func(c *gin.Context) {
		Controllers.UpdatePassword(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/verify-admin-reset-code", "Verify admin-issued PIN and obtain security code for password reset", func(c *gin.Context) {
		Controllers.VerifyAdminResetCode(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/complete-password-reset", "Set new password and keys after admin reset", func(c *gin.Context) {
		Controllers.CompletePasswordReset(c, Services.SiteFrom(c).DB)
	})
	wipeRateLimiter := Middlewares.NewRateLimiter(5, time.Hour)
	r.POST("/user/wipe", wipeRateLimiter.Middleware(), func(c *gin.Context) {
		Controllers.WipeOutMyUser(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/character/field-list/:machine_name", "Get distinct values of a string character custom field", func(c *gin.Context) {
		Controllers.CustomFieldList(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/wanted-character/field-list/:machine_name", "Get distinct values of a string wanted character custom field", func(c *gin.Context) {
		Controllers.WantedCustomFieldList(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/wanted-character/list", "Get list of unclaimed wanted characters", func(c *gin.Context) {
		Controllers.GetWantedCharacterList(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/wanted-character/tree-list", "Get faction tree with unclaimed wanted characters", func(c *gin.Context) {
		Controllers.GetWantedCharacterTreeList(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/wanted-character/get/:id", "Get wanted character details by ID", func(c *gin.Context) {
		Controllers.GetWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/factions/get/wanted", "Get faction tree filtered to factions with active wanted characters", func(c *gin.Context) {
		Controllers.GetWantedFactionTree(c, Services.SiteFrom(c).DB)
	})

	// Optional Auth routes (Context populated if token present, otherwise Guest)
	optionalAuthGroup := r.Group("/")
	optionalAuthGroup.Use(Middlewares.OptionalAuthMiddleware())
	optionalAuthGroup.Use(Middlewares.UserLocaleMiddleware())
	optionalAuthRouter := Router.NewProtectedCustomRouter(optionalAuthGroup)
	optionalAuthRouter.GET("/user/profile/:userID", "Get user profile details", func(c *gin.Context) {
		Controllers.GetUserProfile(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/smiles", "Get smile categories with their smiles, plus the current user's uploaded smiles", func(c *gin.Context) {
		Controllers.GetSmileTree(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/smiles/version", "Get the version of the current user's smile tree, for client cache checks", func(c *gin.Context) {
		Controllers.GetSmileVersion(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/global-settings", "Get all global settings", func(c *gin.Context) {
		Controllers.GetGlobalSettings(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/categories/home", "Get home page categories", func(c *gin.Context) {
		Controllers.GetHomeCategories(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/active-users", "Get currently active users", func(c *gin.Context) {
		Controllers.GetActiveUsers(c)
	})
	optionalAuthRouter.GET("/active-users/activity", "Get full activity info for active users", func(c *gin.Context) {
		Controllers.GetActiveUserActivity(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/guest/activity", "Update guest location for active users list", func(c *gin.Context) {
		Controllers.UpdateGuestLocation(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/search", "Search across buckets", func(c *gin.Context) {
		Controllers.Search(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/search/count", "Get result count for a search query", func(c *gin.Context) {
		Controllers.SearchCount(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/ping", "Health check endpoint", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "pong",
		})
	})
	optionalAuthRouter.GET("/viewforum/:subforum/:page", "Get topics in a subforum by page", func(c *gin.Context) {
		Controllers.GetTopicsBySubforum(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/topic/get/:id", "Get topic details by ID", func(c *gin.Context) {
		Controllers.GetTopic(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/character/get/:id", "Get character details by ID", func(c *gin.Context) {
		Controllers.GetCharacter(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/character-list", "Get list of all characters", func(c *gin.Context) {
		Controllers.GetCharacterList(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/subforum/list-short", "Get list of all subforums", func(c *gin.Context) {
		Controllers.GetShortSubforumList(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/character-autocomplete/:term", "Get list of characters matching search term", func(c *gin.Context) {
		Controllers.GetCharacterAutocomplete(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/episode-autocomplete/:term", "Get list of episodes matching search term, optionally filtered to current user's episodes", func(c *gin.Context) {
		Controllers.GetEpisodeAutocomplete(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/mask-autocomplete/:term", "Get list of masks matching search term", func(c *gin.Context) {
		Controllers.GetMaskAutocomplete(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/wanted-character-autocomplete/:term", "Get list of wanted characters matching search term", func(c *gin.Context) {
		Controllers.GetWantedCharacterAutocomplete(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/claim-autocomplete/:term", "Get list of claims not linked to wanted characters matching search term", func(c *gin.Context) {
		Controllers.GetClaimAutocomplete(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/claim-record/create", "Create a new claim record for a wanted character or claim", func(c *gin.Context) {
		Controllers.CreateClaimRecord(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/claim-record/revoke", "Revoke an active claim record", func(c *gin.Context) {
		Controllers.RevokeClaim(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/faction/create-pending", "Create a new faction in pending status", func(c *gin.Context) {
		Controllers.CreatePendingFaction(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/role-claim/create", "Create a new role claim with character name and faction", func(c *gin.Context) {
		Controllers.CreateNewRoleClaim(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/factions/get", "Get faction tree", func(c *gin.Context) {
		Controllers.GetActiveFactionTree(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/faction-children/:parent_id/get", "Get child factions by parent ID", func(c *gin.Context) {
		Controllers.GetFactionChildren(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/faction/:faction_id", "Get a faction for its public page", func(c *gin.Context) {
		Controllers.GetFactionPage(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/faction/:faction_id/topics", "List general and lore topics linked to a faction", func(c *gin.Context) {
		Controllers.ListFactionTopics(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/chronologies", "List chronologies, optionally of one faction", func(c *gin.Context) {
		Controllers.ListChronologies(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/chronology/:id", "Get a chronology", func(c *gin.Context) {
		Controllers.GetChronology(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/chronology/:id/events", "Get a page of a chronology's events", func(c *gin.Context) {
		Controllers.GetChronologyEvents(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/playlist/:id", "Get a playlist with its tracks", func(c *gin.Context) {
		Controllers.GetPlaylist(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/associations/:entity_type/:entity_id", "Get the playlists attached to a character, wanted character or scene", func(c *gin.Context) {
		Controllers.GetTargetAssociations(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/draft/:session_key/main_style.css", "Get main CSS content for a design draft by session key", func(c *gin.Context) {
		Controllers.GetDesignDraftMainCss(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/draft/:session_key/custom_style.css", "Get custom style CSS content for a design draft by session key", func(c *gin.Context) {
		Controllers.GetDesignDraftCustomStyleCss(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/episodes/get", "Get episode list", func(c *gin.Context) {
		Controllers.GetEpisodes(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/episodes/get-by-mask", "Get episode list for a mask", func(c *gin.Context) {
		Controllers.GetEpisodesByMask(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/subforum/get/:id", "Get subforum details by ID", func(c *gin.Context) {
		Controllers.GetSubforum(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/topic-posts/:id", "Get posts in a topic by page", func(c *gin.Context) {
		Controllers.GetPostsByTopic(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/user-posts/:user_id", "Get posts by a specific user", func(c *gin.Context) {
		Controllers.GetPostsByUser(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/character-posts/:character_id", "Get posts written as a specific character", func(c *gin.Context) {
		Controllers.GetPostsByCharacter(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/users/page/:page_type/:page_id", "Get users currently viewing a page", func(c *gin.Context) {
		Controllers.GetUsersByPage(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/user/character-profiles-topic/:topicID", "Get current user's character profiles for a topic", func(c *gin.Context) {
		Controllers.GetCharacterProfilesByUserAndTopic(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/post/create", "Create a new post in a topic", func(c *gin.Context) {
		Controllers.CreatePost(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.POST("/post/preview", "Preview a post without saving", func(c *gin.Context) {
		Controllers.PreviewPost(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/active-topics", "Get list of active topics", func(c *gin.Context) {
		Controllers.GetActiveTopics(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/active-topic-count", "Get count of active topics", func(c *gin.Context) {
		Controllers.GetActiveTopicCount(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/character-profile/get/:id", "Get character profile details by ID", func(c *gin.Context) {
		Controllers.GetCharacterProfile(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/mask/:id", "Get mask by ID", func(c *gin.Context) {
		Controllers.GetMask(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/user-masks/:userID", "Get user's masks", func(c *gin.Context) {
		Controllers.GetUserMasks(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/post/:id", "Get post by ID", func(c *gin.Context) {
		Controllers.GetPostById(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/additional-navlink/list", "Get additional navlinks visible to the current user", func(c *gin.Context) {
		Controllers.GetAdditionalNavlinkListByUser(c, Services.SiteFrom(c).DB)
	})

	// Auth-only routes (JWT required, no per-route permission check — controller handles authorization)
	authOnlyGroup := r.Group("/")
	authOnlyGroup.Use(Middlewares.AuthMiddleware())
	authOnlyGroup.Use(Middlewares.UserLocaleMiddleware())
	authOnlyRouter := Router.NewCustomRouter(authOnlyGroup)

	authOnlyRouter.GET("/admin/backup", "Download a full SQL backup of the database", func(c *gin.Context) {
		Controllers.BackupDB(c)
	})
	authOnlyRouter.POST("/admin/backup/restore", "Restore the database from an uploaded SQL file", func(c *gin.Context) {
		Controllers.RestoreDB(c)
	})
	authOnlyRouter.GET("/admin/backup/files", "Get the state of the forum files archive", func(c *gin.Context) {
		Controllers.GetFilesArchiveStatus(c)
	})
	authOnlyRouter.POST("/admin/backup/files", "Generate a new archive of the forum files, replacing the stored one", func(c *gin.Context) {
		Controllers.GenerateFilesArchive(c)
	})
	authOnlyRouter.GET("/admin/backup/files/download", "Download the stored archive of the forum files", func(c *gin.Context) {
		Controllers.DownloadFilesArchive(c)
	})
	authOnlyRouter.GET("/admin/backup/gdrive", "Get Google Drive backup settings and backup list", func(c *gin.Context) {
		Controllers.GetGDriveBackupSettings(c, Services.SiteFrom(c).DB)
	})
	authOnlyRouter.POST("/admin/backup/gdrive", "Save Google Drive backup settings", func(c *gin.Context) {
		Controllers.UpdateGDriveBackupSettings(c, Services.SiteFrom(c).DB)
	})
	authOnlyRouter.POST("/admin/backup/gdrive/trigger", "Trigger an immediate Google Drive backup", func(c *gin.Context) {
		Controllers.TriggerGDriveBackup(c, Services.SiteFrom(c).DB)
	})
	authOnlyRouter.GET("/admin/backup/gdrive/download/:fileId", "Download a backup file from Google Drive", func(c *gin.Context) {
		Controllers.DownloadGDriveBackup(c, Services.SiteFrom(c).DB)
	})
	// Routes this build adds from init functions (the multi-forum build adds platform backups).
	Router.ApplyAuthOnly(authOnlyRouter)

	// Protected routes
	protectedGroup := r.Group("/")
	protectedGroup.Use(Middlewares.AuthMiddleware())
	protectedGroup.Use(Middlewares.PermissionsMiddleware())
	protectedGroup.Use(Middlewares.UserLocaleMiddleware())
	protectedRouter := Router.NewProtectedCustomRouter(protectedGroup)

	publicRouter.GET("/stats/overall", "Get overall game stats for a time period", func(c *gin.Context) {
		Controllers.GetOverallStats(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/stats/writing-activity", "Get daily post counts for a time period", func(c *gin.Context) {
		Controllers.GetWritingActivity(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/stats/top-writers", "Get top 10 users by post count for a time period", func(c *gin.Context) {
		Controllers.GetTopWriters(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/stats/top-characters", "Get top 10 characters and masks by post count for a time period", func(c *gin.Context) {
		Controllers.GetTopCharacters(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/stats/episodes-by-faction", "Get episode counts by faction (created/finished/archived) for a time period", func(c *gin.Context) {
		Controllers.GetEpisodesByFaction(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/stats/posts-by-faction", "Get post counts by faction for a time period", func(c *gin.Context) {
		Controllers.GetPostsByFaction(c, Services.SiteFrom(c).DB)
	})

	optionalAuthRouter.GET("/features", "Get list of all feature flags", func(c *gin.Context) {
		Features.GetFeaturesHandler(c)
	})
	protectedRouter.GET("/subforum/list-episode", "Get list of subforums where user can create episode topics", func(c *gin.Context) {
		Controllers.GetEpisodeSubforumList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/features/:key/toggle", "Toggle a feature flag on or off", func(c *gin.Context) {
		Features.ToggleFeatureHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/income-types", "Get list of currency income types", func(c *gin.Context) {
		Features.GetCurrencyIncomeTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/active-income-types", "Get list of active currency income types", func(c *gin.Context) {
		Features.GetActiveCurrencyIncomeTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/currency/settings/update", "Update currency settings", func(c *gin.Context) {
		Features.UpdateCurrencySettingsHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/currency/income-types/update", "Update currency income types", func(c *gin.Context) {
		Features.UpdateCurrencyIncomeTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/spend-types", "Get list of currency spend types", func(c *gin.Context) {
		Features.GetCurrencySpendTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/active-spend-types", "Get list of active currency spend types", func(c *gin.Context) {
		Features.GetActiveCurrencySpendTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/currency/spend-types/update", "Update currency spend types", func(c *gin.Context) {
		Features.UpdateCurrencySpendTypesHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-top/create", "Create a post top", func(c *gin.Context) {
		Features.CreatePostTopHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-top/:id/update", "Update a post top", func(c *gin.Context) {
		Features.UpdatePostTopHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-top/:id", "Get post top", func(c *gin.Context) {
		Features.GetPostTopHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/user/amount", "Get current user's currency amount", func(c *gin.Context) {
		Features.GetUserCurrencyAmountHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/currency/user/:user_id/transactions", "Get user's currency transactions", func(c *gin.Context) {
		Features.GetUserCurrencyTransactionsHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/currency/user/:user_id/transactions/add", "Add a currency transaction for a user", func(c *gin.Context) {
		Features.AddUserCurrencyTransactionHandler(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/create", "Create a new character", func(c *gin.Context) {
		Controllers.CreateCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/preview", "Preview a character without saving", func(c *gin.Context) {
		Controllers.PreviewCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/update/:id", "Update character by ID", func(c *gin.Context) {
		Controllers.UpdateCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/:id/avatar", "Upload and save a character's avatar", func(c *gin.Context) {
		Controllers.UploadCharacterAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/characters", "Get current user's characters", func(c *gin.Context) {
		Controllers.GetUserCharacters(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/character-profiles", "Get current user's character profiles", func(c *gin.Context) {
		Controllers.GetCharacterProfilesByUser(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/faction-tree", "Get faction tree by ID", func(c *gin.Context) {
		Controllers.GetFactionTree(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/faction/create", "Create a new faction", func(c *gin.Context) {
		Controllers.CreateFaction(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/factions/pending", "Get pending factions", func(c *gin.Context) {
		Controllers.GetPendingFactions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/faction/update/:id", "Update faction by ID", func(c *gin.Context) {
		Controllers.UpdateFactionById(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/faction/delete/:id", "Delete faction by ID", func(c *gin.Context) {
		Controllers.DeleteFaction(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/faction/:faction_id/topic-candidates/:term", "Search general and lore topics that can be linked to a faction", func(c *gin.Context) {
		Controllers.GetFactionTopicCandidates(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/faction/:faction_id/topics/add", "Link a general or lore topic to a faction", func(c *gin.Context) {
		Controllers.LinkFactionTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/faction/:faction_id/topics/delete/:topic_id", "Unlink a topic from a faction", func(c *gin.Context) {
		Controllers.UnlinkFactionTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/entity-access/:type/:id", "List who was given access to one entity", func(c *gin.Context) {
		Controllers.GetEntityAccess(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/entity-access/:type/:id/grant", "Give a user, character, faction or role access to one entity", func(c *gin.Context) {
		Controllers.GrantEntityAccess(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/entity-access/delete/:id", "Take back access given to one entity", func(c *gin.Context) {
		Controllers.RevokeEntityAccess(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology/create", "Create a chronology", func(c *gin.Context) {
		Controllers.CreateChronology(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology/update/:id", "Update a chronology", func(c *gin.Context) {
		Controllers.UpdateChronology(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology/delete/:id", "Delete a chronology", func(c *gin.Context) {
		Controllers.DeleteChronology(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/chronology/:id/episode-values/:episode_id", "Get which event values a scene provides for a chronology", func(c *gin.Context) {
		Controllers.GetChronologyEpisodeValues(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/chronology/:id/event-groups", "List a chronology's event groups", func(c *gin.Context) {
		Controllers.GetChronologyEventGroups(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology/:id/event/create", "Add an event to a chronology", func(c *gin.Context) {
		Controllers.CreateChronologyEvent(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology-event/update/:id", "Update a chronology event", func(c *gin.Context) {
		Controllers.UpdateChronologyEvent(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/chronology-event/delete/:id", "Delete a chronology event", func(c *gin.Context) {
		Controllers.DeleteChronologyEvent(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/playlists/mine", "List the current user's playlists", func(c *gin.Context) {
		Controllers.ListMyPlaylists(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist/create", "Create a playlist", func(c *gin.Context) {
		Controllers.CreatePlaylist(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist/update/:id", "Rename a playlist", func(c *gin.Context) {
		Controllers.UpdatePlaylist(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist/delete/:id", "Delete a playlist", func(c *gin.Context) {
		Controllers.DeletePlaylist(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist/:id/entry/create", "Add tracks to a playlist", func(c *gin.Context) {
		Controllers.CreatePlaylistEntries(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist-entry/update/:id", "Update a playlist track", func(c *gin.Context) {
		Controllers.UpdatePlaylistEntry(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist-entry/delete/:id", "Delete a playlist track", func(c *gin.Context) {
		Controllers.DeletePlaylistEntry(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/playlist-entry/move/:id", "Move a playlist track up or down", func(c *gin.Context) {
		Controllers.MovePlaylistEntry(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/association/create", "Attach a playlist to a character, wanted character or scene", func(c *gin.Context) {
		Controllers.CreateAssociation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/association/approve/:id", "Approve a proposed playlist", func(c *gin.Context) {
		Controllers.ApproveAssociation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/association/decline/:id", "Decline a proposed playlist", func(c *gin.Context) {
		Controllers.DeclineAssociation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/association/delete/:id", "Detach a playlist", func(c *gin.Context) {
		Controllers.DeleteAssociation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/global-settings/update", "Update global settings", func(c *gin.Context) {
		Controllers.UpdateGlobalSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/my-claim-records", "Get current user's active claim records for wanted characters", func(c *gin.Context) {
		Controllers.GetMyClaimRecords(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/character-claims", "Get list of all character claims grouped by faction", func(c *gin.Context) {
		Controllers.GetCharacterClaims(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character-claim/create", "Create a new character claim", func(c *gin.Context) {
		Controllers.CreateCharacterClaim(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character-claim/delete/:id", "Delete a character claim", func(c *gin.Context) {
		Controllers.DeleteCharacterClaim(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/claim-record/:id/close", "Close an active claim record", func(c *gin.Context) {
		Controllers.CloseActiveClaimRecord(c, Services.SiteFrom(c).DB)
	})

	// Character Template routes
	publicRouter.GET("/template/episode/get", "Get episode template (public)", func(c *gin.Context) {
		c.Params = append(c.Params, gin.Param{Key: "type", Value: "episode"})
		Controllers.GetTemplate(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/template/wanted_character/get", "Get wanted character template (public)", func(c *gin.Context) {
		c.Params = append(c.Params, gin.Param{Key: "type", Value: "wanted_character"})
		Controllers.GetTemplate(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/custom-field/autocomplete", "Autocomplete distinct string custom field values", func(c *gin.Context) {
		Controllers.CustomFieldAutocomplete(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/template/:type/get", "Get character template by type", func(c *gin.Context) {
		Controllers.GetTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/template/:type/update", "Update character template by type", func(c *gin.Context) {
		Controllers.UpdateTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/create", "Create a new episode", func(c *gin.Context) {
		Controllers.CreateEpisode(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/wanted-character/create", "Create a new wanted character", func(c *gin.Context) {
		Controllers.CreateWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/wanted-character/preview", "Preview a wanted character without saving", func(c *gin.Context) {
		Controllers.PreviewWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/wanted-character/update/:id", "Update a wanted character by ID", func(c *gin.Context) {
		Controllers.UpdateWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/preview", "Preview an episode without saving", func(c *gin.Context) {
		Controllers.PreviewEpisode(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/update/:id", "Update episode by ID", func(c *gin.Context) {
		Controllers.UpdateEpisode(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/permission-matrix/get", "Get permission matrix", func(c *gin.Context) {
		Controllers.GetPermissionMatrix(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/permission-matrix/update", "Update permission matrix", func(c *gin.Context) {
		Controllers.UpdatePermissionMatrix(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post/update/:id", "Update post by ID", func(c *gin.Context) {
		Controllers.UpdatePost(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post/delete/:id", "Soft-delete a post by ID", func(c *gin.Context) {
		Controllers.DeletePost(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topic/delete/:id", "Soft-delete a topic by ID", func(c *gin.Context) {
		Controllers.DeleteTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/topic/:topic_id/latest", "Get the latest unpublished draft for a topic", func(c *gin.Context) {
		Controllers.GetLatestPostDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/entity/:entity_type/latest", "Get the latest unpublished entity draft by type", func(c *gin.Context) {
		Controllers.GetLatestEntityDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/list/:draft_id", "List all versions of a draft", func(c *gin.Context) {
		Controllers.ListPostDrafts(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/:id", "Get a single draft version by ID", func(c *gin.Context) {
		Controllers.GetPostDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-draft/create", "Create a new draft version", func(c *gin.Context) {
		Controllers.CreatePostDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-draft/update/:id", "Update a draft version", func(c *gin.Context) {
		Controllers.UpdatePostDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/delete/:id", "Delete a single draft version", func(c *gin.Context) {
		Controllers.DeletePostDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/post-draft/delete-group/:draft_id", "Delete all versions of a draft", func(c *gin.Context) {
		Controllers.DeletePostDraftGroup(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character-profile/update/:id", "Update character profile by ID", func(c *gin.Context) {
		Controllers.CharacterProfileUpdate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character-profile/preview", "Preview an unsaved character profile or mask", func(c *gin.Context) {
		Controllers.PreviewCharacterProfile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character-profile/:id/avatar", "Upload and save a character profile's avatar (characters only; masks use /mask/:id/avatar)", func(c *gin.Context) {
		Controllers.UploadCharacterProfileAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topic/create", "Create topic", func(c *gin.Context) {
		Controllers.CreateTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topic/update/:id", "Update topic by ID", func(c *gin.Context) {
		Controllers.UpdateTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topic/:id/subscribe", "Subscribe to a topic", func(c *gin.Context) {
		Controllers.SubscribeToTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topic/:id/unsubscribe", "Unsubscribe from a topic", func(c *gin.Context) {
		Controllers.UnsubscribeFromTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/subscribed-topics", "Get current user's topic subscriptions", func(c *gin.Context) {
		Controllers.GetUserSubscribedTopics(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user-dashboard/create-permissions", "List the subforums where the current user may create each kind of topic", func(c *gin.Context) {
		Controllers.GetDashboardCreatePermissions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user-dashboard/tabs", "List the current user's dashboard tabs (active characters, masks in active scenes)", func(c *gin.Context) {
		Controllers.GetDashboardTabs(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user-dashboard/episodes/:kind/:id/:group", "Get a page of a dashboard character's or mask's scenes by group", func(c *gin.Context) {
		Controllers.GetDashboardEpisodes(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user-dashboard/factions/:character_id", "Get a dashboard character's factions with new scenes and linked topics", func(c *gin.Context) {
		Controllers.GetDashboardFactions(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/lore-topic/:id/pages", "Get lore pages by topic ID", func(c *gin.Context) {
		Controllers.GetLorePagesByTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/lore-topic/:id/posts", "Get posts of a lore topic with lore page data", func(c *gin.Context) {
		Controllers.GetLoreTopicPosts(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/lore-topic/create", "Create lore topic", func(c *gin.Context) {
		Controllers.CreateLoreTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/lore-topic/update/:id", "Update lore topic by ID", func(c *gin.Context) {
		Controllers.UpdateLoreTopic(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/lore-page/create", "Create a lore page", func(c *gin.Context) {
		Controllers.CreateLorePage(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/lore-page/update/:id", "Update lore page by ID", func(c *gin.Context) {
		Controllers.UpdateLorePage(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/lore-page/delete/:id", "Delete lore page by ID", func(c *gin.Context) {
		Controllers.DeleteLorePage(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topics/move", "Move topics to a different subforum", func(c *gin.Context) {
		Controllers.MoveTopics(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/posts/move", "Move posts to a different topic", func(c *gin.Context) {
		Controllers.MovePosts(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/topics/bulk-update", "Bulk update topics", func(c *gin.Context) {
		Controllers.BulkUpdateTopics(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/topics/delete", "Batch delete topics (sets status to deleted)", func(c *gin.Context) {
		Controllers.BatchDeleteTopics(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/notifications/types", "Get list of notification types", func(c *gin.Context) {
		Controllers.GetNotificationTypes(c)
	})
	protectedRouter.GET("/notifications/unread", "Get unread notifications for the current user", func(c *gin.Context) {
		Controllers.GetUnreadNotifications(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/notifications/settings", "Get notification settings for the current user", func(c *gin.Context) {
		Controllers.GetNotificationSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/notifications/settings/update", "Update a notification setting", func(c *gin.Context) {
		Controllers.UpdateNotificationSetting(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/notifications/dismiss/:id", "Mark a notification as read", func(c *gin.Context) {
		Controllers.DismissNotification(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/push/vapid-public-key", "Get VAPID public key for push notification subscription", func(c *gin.Context) {
		Controllers.GetVAPIDPublicKey(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/push/subscribe", "Save a push notification subscription", func(c *gin.Context) {
		Controllers.SubscribePushNotifications(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/push/unsubscribe", "Remove a push notification subscription", func(c *gin.Context) {
		Controllers.UnsubscribePushNotifications(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/accept/:id", "Accept a character", func(c *gin.Context) {
		Controllers.AcceptCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/deactivate/:id", "Deactivate a character", func(c *gin.Context) {
		Controllers.DeactivateCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/decline/:id", "Decline a pending character", func(c *gin.Context) {
		Controllers.DeclineCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/pending/:id", "Set a character to pending state", func(c *gin.Context) {
		Controllers.PendingCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/activate/:id", "Activate a character", func(c *gin.Context) {
		Controllers.ActivateCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/character/:id/wanted-reclaim", "Get the wanted character a character could claim again on activation", func(c *gin.Context) {
		Controllers.GetCharacterWantedReclaim(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/deactivate/:id", "Deactivate an episode", func(c *gin.Context) {
		Controllers.DeactivateEpisode(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/:id/status", "Update episode status (participants or change_status right)", func(c *gin.Context) {
		Controllers.UpdateEpisodeStatus(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/episode/:id/my-custom-avatars", "Get custom avatars for the current user's characters in an episode", func(c *gin.Context) {
		Controllers.GetMyEpisodeCustomAvatars(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/:id/character/:character_id/custom-avatar", "Set a custom avatar for a character in an episode", func(c *gin.Context) {
		Controllers.SetEpisodeCustomAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/:id/character/:character_id/custom-avatar/remove", "Remove a character's custom avatar in an episode", func(c *gin.Context) {
		Controllers.DeleteEpisodeCustomAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/:id/warnings-consent", "Record that the user has seen the warnings for an episode", func(c *gin.Context) {
		Controllers.AddEpisodeWarningsConsent(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/episode/activate/:id", "Activate an episode", func(c *gin.Context) {
		Controllers.ActivateEpisode(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/wanted-character/deactivate/:id", "Deactivate a wanted character", func(c *gin.Context) {
		Controllers.DeactivateWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/wanted-character/activate/:id", "Activate a wanted character", func(c *gin.Context) {
		Controllers.ActivateWantedCharacter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/avatar", "Upload and save the current user's avatar", func(c *gin.Context) {
		Controllers.UploadUserAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/do-not-blur", "Set do-not-blur preference for the current user", func(c *gin.Context) {
		Controllers.SetDoNotBlur(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/settings/update", "Update user settings", func(c *gin.Context) {
		Controllers.UpdateSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/absence", "Create an absence record for the current user", func(c *gin.Context) {
		Controllers.CreateAbsence(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/user/absence/:id", "Delete (soft-delete) an absence record owned by the current user", func(c *gin.Context) {
		Controllers.DeleteAbsence(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/:user_id/absence", "Create an absence record for any user (admin)", func(c *gin.Context) {
		Controllers.AdminCreateAbsence(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/character/immunity", "Add auto-archiving immunity for a character (admin)", func(c *gin.Context) {
		Controllers.AdminAddImmunity(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/character/immunity/buy", "Buy auto-archiving immunity for a character using currency", func(c *gin.Context) {
		Controllers.BuyAutoArchivingImmunity(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/archive", "Archive the current user's account and deactivate all their characters", func(c *gin.Context) {
		Controllers.ArchiveAccount(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/ban/:id", "Ban a user by ID and deactivate all their characters", func(c *gin.Context) {
		Controllers.BanUser(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/reactivate/:id", "Reactivate an archived user by ID", func(c *gin.Context) {
		Controllers.ReactivateUser(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/delete/:id", "Delete a user account: removes general posts, reassigns game posts, deletes the user", func(c *gin.Context) {
		Controllers.AdminWipeUser(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/users/:id/reset-password", "Reset a user's password and invalidate their encryption keys (admin)", func(c *gin.Context) {
		Controllers.AdminResetPassword(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/characters/archiving-warnings", "Get active characters approaching auto-archiving threshold", func(c *gin.Context) {
		Controllers.GetArchivingWarnings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/user-list", "Get full user list for admin panel", func(c *gin.Context) {
		Controllers.GetAdminUserList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/character-list", "Get full character list for admin panel", func(c *gin.Context) {
		Controllers.GetAdminCharacterList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/character/:id/protection-history", "Get absences and immunities for a character", func(c *gin.Context) {
		Controllers.GetCharacterProtectionHistory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/character/database-field-schema", "Get all unique field machine name + type combinations from character_main", func(c *gin.Context) {
		Controllers.CharacterFieldSchema(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/character-profile/database-field-schema", "Get all unique field machine name + type combinations from character_profile_main", func(c *gin.Context) {
		Controllers.CharacterProfileFieldSchema(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/episode/database-field-schema", "Get all unique field machine name + type combinations from episode_main", func(c *gin.Context) {
		Controllers.EpisodeFieldSchema(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/wanted-character/database-field-schema", "Get all unique field machine name + type combinations from wanted_character_main", func(c *gin.Context) {
		Controllers.WantedCharacterFieldSchema(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/create", "Create a new user account (admin)", func(c *gin.Context) {
		Controllers.CreateUser(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/update/:id", "Update another user's username, avatar or signature (edit_others_user_data)", func(c *gin.Context) {
		Controllers.UpdateUserData(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/:user_id/avatar", "Upload another user's avatar (edit_others_user_data)", func(c *gin.Context) {
		Controllers.UploadOtherUserAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/mask/create", "Create a new mask", func(c *gin.Context) {
		Controllers.CreateMask(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/mask/update/:id", "Update mask by ID", func(c *gin.Context) {
		Controllers.UpdateMask(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/mask/:id/avatar", "Upload and save a mask's avatar", func(c *gin.Context) {
		Controllers.UploadMaskAvatar(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/save-keys", "Save user's public and private keys", func(c *gin.Context) {
		Controllers.SaveKeys(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/private-key", "Get current user's active private key", func(c *gin.Context) {
		Controllers.GetPrivateKey(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/public-key/:userID", "Get public key by user ID", func(c *gin.Context) {
		Controllers.GetPublicKeyByUserId(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/direct-chat/create", "Create or find a direct chat with a user", func(c *gin.Context) {
		Controllers.CreateDirectChat(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/direct-chat/message/create", "Send a direct chat message", func(c *gin.Context) {
		Controllers.CreateDirectChatMessage(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/direct-chat/:chatID", "Get direct chat details", func(c *gin.Context) {
		Controllers.GetDirectChat(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/direct-chat/:chatID/messages", "Get messages in a direct chat", func(c *gin.Context) {
		Controllers.GetLastMessages(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/direct-chat/:chatID/messages/:messageID/before", "Get messages before a given message", func(c *gin.Context) {
		Controllers.GetMessagesBefore(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/direct-chat/:chatID/messages/:messageID/after", "Get messages after a given message", func(c *gin.Context) {
		Controllers.GetMessagesAfter(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/direct-chat/:chatID/block", "Block a direct chat", func(c *gin.Context) {
		Controllers.BlockDirectChat(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/direct-chat/:chatID/unblock", "Unblock a direct chat", func(c *gin.Context) {
		Controllers.UnblockDirectChat(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/direct-chats", "Get list of current user's direct chats", func(c *gin.Context) {
		Controllers.GetDirectChatList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/image/upload", "Upload an image to imgbb", func(c *gin.Context) {
		Controllers.UploadImage(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/smile/upload", "Upload a smile image for the current user", func(c *gin.Context) {
		Controllers.UploadUserSmile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/smile/delete/:id", "Delete one of the current user's uploaded smiles", func(c *gin.Context) {
		Controllers.DeleteUserSmile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/smile/order", "Save the current user's order of smiles", func(c *gin.Context) {
		Controllers.SetSmileOrder(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/category/create", "Create a new category", func(c *gin.Context) {
		Controllers.CreateCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/category/update/:id", "Update category by ID", func(c *gin.Context) {
		Controllers.UpdateCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/subforum/create", "Create a new subforum", func(c *gin.Context) {
		Controllers.CreateSubforum(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/subforum/update/:id", "Update subforum by ID", func(c *gin.Context) {
		Controllers.UpdateSubforum(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/category/delete/:id", "Delete category by ID", func(c *gin.Context) {
		Controllers.DeleteCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/subforum/delete/:id", "Delete subforum by ID", func(c *gin.Context) {
		Controllers.DeleteSubforum(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user/private-key-check", "Check if user has private keys or private messages", func(c *gin.Context) {
		Controllers.PrivateKeyCheck(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/save-recovery-keys", "Save recovery private keys for the current user", func(c *gin.Context) {
		Controllers.SaveRecoveryKeys(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/widget-type/list", "Get list of all widget types", func(c *gin.Context) {
		Controllers.GetWidgetTypeList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/widget/list", "Get list of all widgets", func(c *gin.Context) {
		Controllers.GetWidgetList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/widget-type/:name/config-template", "Get config template for a widget type by name", func(c *gin.Context) {
		Controllers.GetWidgetTypeConfigTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/widget/create", "Create a new widget", func(c *gin.Context) {
		Controllers.CreateWidget(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/widget/:id", "Get widget by ID", func(c *gin.Context) {
		Controllers.GetWidget(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/widget/:id/update", "Update widget by ID", func(c *gin.Context) {
		Controllers.UpdateWidget(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/widget/:id/delete", "Delete widget by ID", func(c *gin.Context) {
		Controllers.DeleteWidget(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/panel/list", "Get list of all panels", func(c *gin.Context) {
		Controllers.GetPanelList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/panel/:key", "Get panel by key", func(c *gin.Context) {
		Controllers.GetPanelByName(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.POST("/panel/:key/update", "Update panel by key", func(c *gin.Context) {
		Controllers.UpdatePanelByName(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/panel/preview", "Preview rendered panel content", func(c *gin.Context) {
		Controllers.PanelPreview(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/static-file/upload", "Upload a static file", func(c *gin.Context) {
		Controllers.UploadFile(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/reaction/list", "Get list of all reactions", func(c *gin.Context) {
		Controllers.GetReactionList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/reaction/create", "Upload and create a new reaction", func(c *gin.Context) {
		Controllers.CreateReaction(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/reaction/bulk-upload", "Bulk upload reactions from a ZIP archive", func(c *gin.Context) {
		Controllers.BulkUploadReactions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/reaction/deactivate/:id", "Deactivate a reaction by ID", func(c *gin.Context) {
		Controllers.DeactivateReaction(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/reaction/activate/:id", "Activate a reaction by ID", func(c *gin.Context) {
		Controllers.ActivateReaction(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/reaction/list/active", "Get list of active reactions", func(c *gin.Context) {
		Controllers.GetActiveReactionList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-reaction/create", "React to a post", func(c *gin.Context) {
		Controllers.ReactToPost(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/post-reaction/delete", "Remove your own reaction from a post", func(c *gin.Context) {
		Controllers.RemovePostReaction(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/static-file/list/:file_type", "Get last 3 static files by type", func(c *gin.Context) {
		Controllers.GetStaticFileList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/static-file/revert", "Revert to a specific static file version", func(c *gin.Context) {
		Controllers.AdminRevertStaticFile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/asset/upload", "Upload a file to the public assets folder", func(c *gin.Context) {
		Controllers.UploadAsset(c)
	})
	protectedRouter.GET("/asset/list", "List files in the public assets folder", func(c *gin.Context) {
		Controllers.GetAssetList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/asset/delete", "Delete a file from the public assets folder", func(c *gin.Context) {
		Controllers.DeleteAsset(c)
	})
	protectedRouter.POST("/design-variation/create", "Create a new design variation", func(c *gin.Context) {
		Controllers.CreateDesignVariation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/design-variation/delete/:id", "Delete design variation by ID", func(c *gin.Context) {
		Controllers.DeleteDesignVariation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/design-variation/list", "Get list of all design variations", func(c *gin.Context) {
		Controllers.GetDesignVariationList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/design-variation/update/:id", "Update design variation by ID", func(c *gin.Context) {
		Controllers.UpdateDesignVariation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/design-draft/list", "Get list of all design drafts without CSS content", func(c *gin.Context) {
		Controllers.GetDesignDraftList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/design-draft/get/:id", "Get a design draft by ID with full CSS content", func(c *gin.Context) {
		Controllers.GetDesignDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/design-draft/create", "Create a new design draft from current CSS files", func(c *gin.Context) {
		Controllers.CreateDesignDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/design-draft/update/:id", "Update a design draft by ID", func(c *gin.Context) {
		Controllers.UpdateDesignDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/admin/design-draft/delete/:id", "Delete a design draft by ID", func(c *gin.Context) {
		Controllers.DeleteDesignDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/design-draft/publish/:id", "Publish a design draft to the live CSS files", func(c *gin.Context) {
		Controllers.PublishDesignDraft(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/additional-navlink/create", "Create a new additional navlink", func(c *gin.Context) {
		Controllers.CreateAdditionalNavlink(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/additional-navlink/update/:id", "Update additional navlink by ID", func(c *gin.Context) {
		Controllers.UpdateAdditionalNavlink(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/additional-navlink/list", "Get admin list of all additional navlinks", func(c *gin.Context) {
		Controllers.GetAdditionalNavlinkList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/additional-navlink/delete/:id", "Delete additional navlink by ID", func(c *gin.Context) {
		Controllers.DeleteAdditionalNavlink(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/smile/list", "Get flat list of all smiles", func(c *gin.Context) {
		Controllers.GetSmileList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/smile/upload", "Upload a smile image", func(c *gin.Context) {
		Controllers.UploadSmile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/smile/bulk-upload", "Bulk upload smiles from a ZIP archive", func(c *gin.Context) {
		Controllers.BulkUploadSmiles(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/smile/delete/:id", "Delete smile by ID", func(c *gin.Context) {
		Controllers.DeleteSmile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/smile/update-category/:id", "Update smile's category by ID", func(c *gin.Context) {
		Controllers.UpdateCategoryId(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/smile-category/list", "Get list of all smile categories", func(c *gin.Context) {
		Controllers.GetSmileCategoryList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/smile-category/create", "Create a new smile category", func(c *gin.Context) {
		Controllers.CreateSmileCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/smile-category/update/:id", "Update smile category by ID", func(c *gin.Context) {
		Controllers.UpdateSmileCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/smile-category/delete/:id", "Delete smile category by ID", func(c *gin.Context) {
		Controllers.DeleteSmileCategory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/role/list", "Get list of all roles", func(c *gin.Context) {
		Controllers.GetRoleList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/home", "Get admin home categories (all, including empty)", func(c *gin.Context) {
		Controllers.GetAdminHomeCategories(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/disk-usage", "Get disk usage broken down by owner", func(c *gin.Context) {
		Controllers.GetDiskUsage(c)
	})
	protectedRouter.GET("/admin/health", "Get RAM and CPU health data", func(c *gin.Context) {
		Controllers.GetHealthData(c)
	})
	protectedRouter.GET("/admin/frontend-templates/components", "List customizable frontend components", func(c *gin.Context) {
		Controllers.GetFrontendComponents(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/frontend-templates/designs/*name", "List the named custom templates of a frontend component", func(c *gin.Context) {
		Controllers.GetFrontendTemplateDesigns(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/frontend-templates/design/:id/versions", "List the saved versions of a named custom template", func(c *gin.Context) {
		Controllers.GetFrontendTemplateDesignVersions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/frontend-templates/design/create", "Create a named custom template with its first version", func(c *gin.Context) {
		Controllers.CreateFrontendTemplateDesign(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/frontend-templates/design/:id/rename", "Rename a named custom template", func(c *gin.Context) {
		Controllers.RenameFrontendTemplateDesign(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/frontend-templates/component/version/:id", "Get a specific saved template version by ID", func(c *gin.Context) {
		Controllers.GetFrontendComponentVersion(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/frontend-templates/component/save", "Save a new version of a named custom template", func(c *gin.Context) {
		Controllers.SaveFrontendComponentTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/frontend-templates/component/:id/publish", "Publish a saved template version (live on visitors' next page load)", func(c *gin.Context) {
		Controllers.PublishFrontendComponentTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/frontend-templates/component/unpublish/*name", "Remove a component from the active custom templates and revert to default", func(c *gin.Context) {
		Controllers.UnpublishFrontendComponentTemplate(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/sonic/cursors", "Get Sonic ingest cursors for all buckets", func(c *gin.Context) {
		Controllers.GetSonicCursors(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/sonic/catchup/:bucket", "Catch up Sonic ingestion for a specific bucket", func(c *gin.Context) {
		Controllers.CatchUpSonicBucket(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/sonic/rebuild/:bucket", "Flush a Sonic bucket and ingest it again from the start", func(c *gin.Context) {
		Controllers.RebuildSonicBucket(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/qdrant/cursors", "Get Qdrant ingest cursors for all buckets", func(c *gin.Context) {
		Controllers.GetQdrantCursors(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/qdrant/status", "Get Qdrant vector counts per collection", func(c *gin.Context) {
		Controllers.GetQdrantCollectionStatus(c)
	})
	protectedRouter.POST("/admin/qdrant/catchup/:bucket", "Re-embed and upsert all content for a Qdrant bucket", func(c *gin.Context) {
		Controllers.QdrantCatchUpBucket(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/qdrant/subforum-matrix", "Get vector search subforum×bucket matrix", func(c *gin.Context) {
		Controllers.GetVectorSearchMatrix(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/qdrant/subforum-matrix/update", "Replace all vector search subforum+bucket entries", func(c *gin.Context) {
		Controllers.UpdateVectorSearchMatrix(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/user/roles/:id", "Get user roles", func(c *gin.Context) {
		Controllers.GetUserRoles(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/user/roles/update", "Update user roles", func(c *gin.Context) {
		Controllers.UpdateUserRoles(c, Services.SiteFrom(c).DB)
	})

	// AI Chat routes
	protectedRouter.POST("/ai-chat/message", "Send a message to the AI",
		MCP.InjectionCheckMiddleware("content"),
		func(c *gin.Context) {
			MCP.SendMessage(c, Services.SiteFrom(c).DB)
		})
	protectedRouter.GET("/ai-chat/history", "Get AI chat history for the current user", func(c *gin.Context) {
		MCP.GetAIChatHistory(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/ai-chat/models", "Get available AI models for the configured provider", func(c *gin.Context) {
		MCP.GetAvailableModels(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/ai-chat/clear", "Clear AI chat context for the current user", func(c *gin.Context) {
		MCP.ClearAIContext(c)
	})

	// Fraction settings routes
	publicRouter.GET("/faction/:faction_id/free-format-date", "Get free format date config for a faction", func(c *gin.Context) {
		Controllers.GetFactionFreeFormatDate(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/factions/free-format-date", "Get free format date templates for factions by character IDs", func(c *gin.Context) {
		Controllers.GetFactionFreeFormatDateByCharacters(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/calendars", "List calendar (free format date setting) ids and names", func(c *gin.Context) {
		Controllers.ListFreeFormatDateSettingOptions(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/calendar/:id", "Get a calendar (free format date setting)", func(c *gin.Context) {
		Controllers.GetFreeFormatDateSetting(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/faction-settings/list", "Get list of all faction settings ordered by level", func(c *gin.Context) {
		Controllers.GetFactionSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/faction-setting/create", "Create a new faction setting", func(c *gin.Context) {
		Controllers.CreateFactionSetting(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/faction-setting/update/:id", "Update faction setting by ID", func(c *gin.Context) {
		Controllers.UpdateFactionSetting(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.GET("/admin/free-format-date-settings", "List all free format date settings", func(c *gin.Context) {
		Controllers.ListFreeFormatDateSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/free-format-date-settings/options", "List free format date setting ids and names", func(c *gin.Context) {
		Controllers.ListFreeFormatDateSettingOptions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/free-format-date-settings/:id", "Get a single free format date setting", func(c *gin.Context) {
		Controllers.GetFreeFormatDateSetting(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.POST("/admin/free-format-date-settings", "Create a free format date setting", func(c *gin.Context) {
		Controllers.CreateFreeFormatDateSetting(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/free-format-date-settings/:id", "Update a free format date setting", func(c *gin.Context) {
		Controllers.UpdateFreeFormatDateSetting(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/admin/free-format-date-settings/:id", "Delete a free format date setting", func(c *gin.Context) {
		Controllers.DeleteFreeFormatDateSetting(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/faction-setting/delete/:id", "Delete faction setting by ID", func(c *gin.Context) {
		Controllers.DeleteFactionSetting(c, Services.SiteFrom(c).DB)
	})

	// External app public endpoints
	publicRouter.POST("/external-app/post", "Create a post as an external app (authenticated via X-Api-Key header)", func(c *gin.Context) {
		Controllers.ExternalAppPost(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/puzzles", "Get list of puzzles", func(c *gin.Context) {
		Controllers.GetPuzzles(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/puzzle/:id", "Get a single puzzle by ID", func(c *gin.Context) {
		Controllers.GetPuzzle(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/user/:user_id/puzzle-achievements", "Get puzzle achievements for a user", func(c *gin.Context) {
		Controllers.GetUserPuzzleAchievements(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/puzzle/:id/achievement", "Save a puzzle achievement", func(c *gin.Context) {
		Controllers.SavePuzzleAchievement(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/puzzle/achievement/:id", "Delete own puzzle achievement", func(c *gin.Context) {
		Controllers.DeletePuzzleAchievement(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/puzzle/list", "Get all puzzles including inactive (admin)", func(c *gin.Context) {
		Controllers.AdminGetPuzzles(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/puzzle/:id", "Get a single puzzle by ID (admin)", func(c *gin.Context) {
		Controllers.AdminGetPuzzle(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/puzzle/create", "Create a new puzzle (admin)", func(c *gin.Context) {
		Controllers.AdminCreatePuzzle(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/puzzle/update/:id", "Update a puzzle (admin)", func(c *gin.Context) {
		Controllers.AdminUpdatePuzzle(c, Services.SiteFrom(c).DB)
	})

	publicRouter.GET("/external-app/active-topics", "Get active topics for an external app (authenticated via X-Api-Key header)", func(c *gin.Context) {
		Controllers.ExternalAppGetActiveTopics(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/external-app/topic-first-post", "Get the first post content of a topic (authenticated via X-Api-Key header)", func(c *gin.Context) {
		Controllers.ExternalAppGetTopicFirstPost(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/external-app/get-post/:id", "Get a post by ID (authenticated via X-Api-Key header)", func(c *gin.Context) {
		Controllers.ExternalAppGetPost(c, Services.SiteFrom(c).DB)
	})
	publicRouter.POST("/external-app/update-post/:id", "Update a post by ID (authenticated via X-Api-Key header)", func(c *gin.Context) {
		Controllers.ExternalAppUpdatePost(c, Services.SiteFrom(c).DB)
	})

	// External apps routes
	protectedRouter.GET("/admin/external-app/list", "Get list of all external apps", func(c *gin.Context) {
		Controllers.GetExternalAppList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/external-app/create", "Create a new external app with a generated API key", func(c *gin.Context) {
		Controllers.CreateExternalApp(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/external-app/update/:id", "Update external app name or status by ID", func(c *gin.Context) {
		Controllers.UpdateExternalApp(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/external-app/delete/:id", "Delete external app by ID", func(c *gin.Context) {
		Controllers.DeleteExternalApp(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/external-app/:id/permissions", "Get permissions for an external app", func(c *gin.Context) {
		Controllers.GetExternalAppPermissions(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/external-app/:id/permission/create", "Add a permission to an external app", func(c *gin.Context) {
		Controllers.AddExternalAppPermission(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/external-app/:id/permission/delete", "Remove a permission from an external app", func(c *gin.Context) {
		Controllers.DeleteExternalAppPermission(c, Services.SiteFrom(c).DB)
	})

	// Standard warnings routes
	protectedRouter.GET("/standard-warnings", "Get list of standard warnings", func(c *gin.Context) {
		Controllers.GetStandardWarnings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/standard-warning/list", "Get list of all standard warnings (admin)", func(c *gin.Context) {
		Controllers.GetStandardWarnings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/standard-warning/create", "Create a new standard warning", func(c *gin.Context) {
		Controllers.CreateStandardWarning(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/standard-warning/update/:id/:locale", "Update standard warning by ID and locale", func(c *gin.Context) {
		Controllers.UpdateStandardWarning(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/standard-warning/delete/:id/:locale", "Delete standard warning by ID and locale", func(c *gin.Context) {
		Controllers.DeleteStandardWarning(c, Services.SiteFrom(c).DB)
	})

	// Locale routes
	publicRouter.GET("/locales", "Get list of available locales", func(c *gin.Context) {
		Controllers.GetLocales(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/locale/runtime.js", "Installed languages as a script for the frontend", func(c *gin.Context) {
		Controllers.GetLocalesScript(c, Services.SiteFrom(c).DB)
	})
	publicRouter.GET("/locale/translations/:code", "Frontend strings of an installed language", func(c *gin.Context) {
		Controllers.GetLocaleTranslations(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/locale/:id/download/frontend", "Download frontend locale file", func(c *gin.Context) {
		Controllers.DownloadFrontEndLocaleFile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/locale/:id/download/backend", "Download backend locale file", func(c *gin.Context) {
		Controllers.DownloadBackEndLocaleFile(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/locale/upload", "Upload a new locale (.ts and .json files)", func(c *gin.Context) {
		Controllers.UploadLocale(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/locale/:id/reupload", "Replace a locale's frontend and/or backend translations", func(c *gin.Context) {
		Controllers.ReuploadLocaleFiles(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/locale/:id/install", "Install a locale (make it available to users)", func(c *gin.Context) {
		Controllers.InstallLocale(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/locale/:id/uninstall", "Uninstall a locale (withdraw it from users)", func(c *gin.Context) {
		Controllers.UninstallLocale(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/locale/:id/delete", "Delete an uninstalled locale", func(c *gin.Context) {
		Controllers.DeleteLocale(c, Services.SiteFrom(c).DB)
	})

	// User data migration routes
	protectedRouter.GET("/user-data-migration/list", "Get list of all data migration processings for the current user", func(c *gin.Context) {
		Controllers.GetUserDataProcessingList(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/user-data-migration/processing/:id", "Get a single user data processing record by ID", func(c *gin.Context) {
		Controllers.GetUserDataProcessing(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user-data-migration/create-processing", "Create a new user data processing record in pending status", func(c *gin.Context) {
		Controllers.CreateUserDataProcessing(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user-data-migration/process-mybb-topic", "Parse a MyBB topic JSON export and save posts to user_data_migration", func(c *gin.Context) {
		Controllers.ProcessMybbTopicJson(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user-data-migration/publish", "Publish processed migration posts to a topic in original order", func(c *gin.Context) {
		Controllers.UserDataProcessingPublish(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user-data-migration/update-character-map", "Set character IDs for original user IDs in a processing record", func(c *gin.Context) {
		Controllers.UpdateUserCharacterMap(c, Services.SiteFrom(c).DB)
	})

	// User subforum settings routes
	protectedRouter.GET("/user/subforum-settings", "Get current user's subforum settings", func(c *gin.Context) {
		Controllers.GetUserSubforumSettings(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/user/subforum-settings/update-all", "Replace all subforum settings for the current user", func(c *gin.Context) {
		Controllers.UpdateAllUserSubforumSettings(c, Services.SiteFrom(c).DB)
	})

	// Interactive map routes
	optionalAuthRouter.GET("/interactive-map/list", "Get list of interactive maps (public only for guests)", func(c *gin.Context) {
		Controllers.GetInteractiveMapList(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/interactive-map/:id", "Get an interactive map by ID (public check for guests)", func(c *gin.Context) {
		Controllers.GetInteractiveMap(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/interactive-map/create", "Create a new interactive map", func(c *gin.Context) {
		Controllers.CreateInteractiveMap(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/interactive-map/update/:id", "Update an interactive map by ID", func(c *gin.Context) {
		Controllers.UpdateInteractiveMap(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/interactive-map/delete/:id", "Delete an interactive map by ID", func(c *gin.Context) {
		Controllers.DeleteInteractiveMap(c, Services.SiteFrom(c).DB)
	})

	optionalAuthRouter.POST("/arc/list", "Get list of arcs with filters (public only for guests)", func(c *gin.Context) {
		Controllers.GetArcList(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/arc/:id", "Get an arc by ID (public check for guests)", func(c *gin.Context) {
		Controllers.GetArc(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/arc/:id/episodes", "Get list of episodes for an arc", func(c *gin.Context) {
		Controllers.GetArcEpisodes(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/arc/create", "Create a new arc", func(c *gin.Context) {
		Controllers.CreateArc(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/arc/update/:id", "Update an arc by ID", func(c *gin.Context) {
		Controllers.UpdateArc(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/arc/delete/:id", "Delete an arc by ID", func(c *gin.Context) {
		Controllers.DeleteArc(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/npc/:id", "Get an NPC by ID", func(c *gin.Context) {
		Controllers.GetNPC(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/npc/:id/topics", "Get topics where an NPC appears", func(c *gin.Context) {
		Controllers.GetNPCTopics(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/arc/:id/npcs", "Get list of NPCs for an arc", func(c *gin.Context) {
		Controllers.GetArcNPCs(c, Services.SiteFrom(c).DB)
	})
	optionalAuthRouter.GET("/arc/:id/npcs/search", "Search NPCs by name for an arc", func(c *gin.Context) {
		Controllers.SearchNPCs(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/npc/create", "Create a new NPC for an arc", func(c *gin.Context) {
		Controllers.CreateNPC(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/npc/update/:id", "Update an NPC by ID", func(c *gin.Context) {
		Controllers.UpdateNPC(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/npc/delete/:id", "Delete an NPC by ID", func(c *gin.Context) {
		Controllers.DeleteNPC(c, Services.SiteFrom(c).DB)
	})

	// AI Agent routes (admin only)
	protectedRouter.GET("/admin/ai-agent/list", "Get list of all AI agents", func(c *gin.Context) {
		Controllers.AdminListAiAgents(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-agent/:id", "Get a single AI agent by ID", func(c *gin.Context) {
		Controllers.AdminGetAiAgent(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-agent-implementation/list", "Get list of all AI agent implementations", func(c *gin.Context) {
		Controllers.AdminListAiAgentImplementations(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-agent-implementation/:id", "Get a single AI agent implementation by ID", func(c *gin.Context) {
		Controllers.AdminGetAiAgentImplementation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/ai-agent-implementation/create", "Create a new AI agent implementation", func(c *gin.Context) {
		Controllers.AdminCreateAiAgentImplementation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/ai-agent-implementation/update/:id", "Update an AI agent implementation", func(c *gin.Context) {
		Controllers.AdminUpdateAiAgentImplementation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-agent-implementation/delete/:id", "Delete an AI agent implementation", func(c *gin.Context) {
		Controllers.AdminDeleteAiAgentImplementation(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/ai-agent-implementation/:id/call", "Trigger an AI agent implementation", func(c *gin.Context) {
		Controllers.AdminCallAiAgentImplementation(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.POST("/ai/proofread", "Proofread text: fix typos, grammar and punctuation",
		MCP.InjectionCheckMiddleware("text"),
		func(c *gin.Context) {
			Controllers.ProofreadText(c, Services.SiteFrom(c).DB)
		})

	protectedRouter.POST("/ai/proofread/stream", "Proofread text and stream result token by token",
		MCP.InjectionCheckMiddleware("text"),
		func(c *gin.Context) {
			Controllers.ProofreadStream(c, Services.SiteFrom(c).DB)
		})

	protectedRouter.POST("/admin/ai-pool/switch", "Switch the active AI model pool at runtime", func(c *gin.Context) {
		Controllers.AdminSwitchAIPool(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-pool/status", "Get current AI model pool status", func(c *gin.Context) {
		Controllers.AdminGetPoolStatus(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-pool/available-models", "List available models from the active AI model pool", func(c *gin.Context) {
		Controllers.AdminListAvailablePoolModels(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.GET("/admin/ai-models", "List all AI models", func(c *gin.Context) {
		Controllers.AdminListAIModels(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.GET("/admin/ai-models/:id", "Get a single AI model by ID", func(c *gin.Context) {
		Controllers.AdminGetAIModel(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/ai-models/create", "Create a new AI model", func(c *gin.Context) {
		Controllers.AdminCreateAIModel(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/ai-models/update/:id", "Update an AI model", func(c *gin.Context) {
		Controllers.AdminUpdateAIModel(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/admin/ai-models/delete/:id", "Delete an AI model", func(c *gin.Context) {
		Controllers.AdminDeleteAIModel(c, Services.SiteFrom(c).DB)
	})

	protectedRouter.GET("/admin/workflow/list", "Get list of all workflows", func(c *gin.Context) {
		Controllers.AdminListWorkflows(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/workflow/create", "Create a new workflow", func(c *gin.Context) {
		Controllers.AdminCreateWorkflow(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.POST("/admin/workflow/update/:id", "Update a workflow by ID", func(c *gin.Context) {
		Controllers.AdminUpdateWorkflow(c, Services.SiteFrom(c).DB)
	})
	protectedRouter.DELETE("/admin/workflow/delete/:id", "Delete a workflow by ID", func(c *gin.Context) {
		Controllers.AdminDeleteWorkflow(c, Services.SiteFrom(c).DB)
	})

	// WebSocket route with special authentication
	wsGroup := r.Group("/")
	wsGroup.Use(Middlewares.WebSocketAuthMiddleware())
	wsRouter := Router.NewCustomRouter(wsGroup)
	wsRouter.GET("/ws", "WebSocket connection endpoint", func(c *gin.Context) {
		Controllers.HandleWebSocket(c, Services.SiteFrom(c).DB)
	})

	Logging.Infof("", "server starting on :8080")
	if err := r.Run(); err != nil { // listen and serve on 0.0.0.0:8080
		Logging.Errorf("", "server stopped: %v", err)
		os.Exit(1)
	}
}

// startSite starts the background work of one forum.
func startSite(site *Services.Site) {
	db := site.DB
	// Before serving: entity permission checks deny everything until the role grants exist.
	if err := Services.InitEntityPermissions(db); err != nil {
		Logging.Errorf(site.Name, "setting up entity permissions: %v", err)
	}
	// Before serving: the template admin pages only show versions that belong to a named template.
	if err := Services.InitCustomTemplateDesigns(db); err != nil {
		Logging.Errorf(site.Name, "grouping custom template versions: %v", err)
	}
	site.Start()
	// Before serving: a files archive interrupted by a restart can never complete.
	Services.RemovePartialFilesArchive(site)

	// Backfill absence_timer_start for any active characters that don't have an entry yet.
	site.Go(func(context.Context) { Services.InitializeAbsenceTimerStart(db) })
	site.Go(func(context.Context) { Services.GetOrCreateVAPIDKeys(db) })
	site.Go(func(context.Context) { Services.InitSiteVectorSearch(site) })

	// Start archiving warning notifier (checks daily, sends notifications at 10/5/3/2/1 days before archiving)
	Services.StartArchivingNotifier(db)

	// Start Google Drive backup scheduler (checks hourly, runs backup per configured frequency)
	Services.StartBackupScheduler(db)

	// Clean up published post drafts older than 1 month (runs weekly)
	Services.StartDraftCleanupScheduler(db)

	MCP.StartSiteAI(db)
}

// startActivityCleanup forgets stale guests every 5 minutes and users inactive for more than
// 10 minutes every minute, on every site.
func startActivityCleanup() {
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			for _, site := range Services.AllSites() {
				site.Guests.Cleanup()
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			for _, site := range Services.AllSites() {
				evictInactiveUsers(site)
			}
		}
	}()
}

func evictInactiveUsers(site *Services.Site) {
	evicted := site.Activity.EvictInactiveUsers(10 * time.Minute)
	if len(evicted) == 0 {
		return
	}
	for _, userID := range evicted {
		Events.Publish(site.DB, Events.UserActivityChanged, Events.UserActivityChangedEvent{UserID: userID})
	}
	Controllers.BroadcastActiveUserActivity(site.DB)
	Controllers.BroadcastActiveUsersToHome(site)
}
