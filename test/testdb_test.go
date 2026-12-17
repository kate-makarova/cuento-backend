package test

import (
	"bytes"
	"cuento-backend/config"
	"cuento-backend/src/Controllers"
	"cuento-backend/src/Entities"
	"cuento-backend/src/Features"
	"cuento-backend/src/MCP"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Router"
	"cuento-backend/src/Services"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// testDBName is fixed on purpose: there is no override that could point the
// tests at the development database.
const testDBName = "cuento_test"

const (
	roleGuest = 1
	roleUser  = 2
	roleAdmin = 3
)

var (
	testDB      *sql.DB // pool used by handlers, same DSN options as production
	schemaDB    *sql.DB // multiStatements pool used only to rebuild the schema
	testDBError error
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	if err := os.Setenv("JWT_SECRET", "test-secret-0123456789abcdef0123456789"); err != nil {
		log.Fatalf("setting JWT_SECRET: %v", err)
	}
	if err := Services.InitI18n("../locales"); err != nil {
		log.Fatalf("loading locales: %v", err)
	}
	testDB, schemaDB, testDBError = openTestDB()
	if testDBError != nil {
		log.Printf("WARNING: database tests will be skipped: %v", testDBError)
	}
	if err := Services.UseSingleSite(testDB); err != nil {
		log.Fatalf("creating the test site: %v", err)
	}

	code := m.Run()

	if testDB != nil {
		testDB.Close()
		schemaDB.Close()
	}
	os.Exit(code)
}

// openTestDB connects with the DB_HOST/DB_PORT/DB_USER/DB_PASSWORD settings but
// always to cuento_test. See developers/local-setup.md for the one-time setup.
func openTestDB() (*sql.DB, *sql.DB, error) {
	cfg := config.LoadDBConfig()
	cfg.Name = testDBName

	db, err := sql.Open("mysql", cfg.DSN())
	if err != nil {
		return nil, nil, fmt.Errorf("opening %s: %w", testDBName, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("connecting to %s on %s:%s: %w", testDBName, cfg.Host, cfg.Port, err)
	}
	schema, err := sql.Open("mysql", cfg.DSN()+"&multiStatements=true")
	if err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("opening %s schema connection: %w", testDBName, err)
	}
	return db, schema, nil
}

// resetDB rebuilds cuento_test from default_tables.sql and permissions.csv, so
// every test starts from the same state a fresh install has. Tests that use it
// share one database and must not call t.Parallel().
func resetDB(t *testing.T) *sql.DB {
	t.Helper()
	if testDB == nil {
		t.Skipf("test database unavailable, skipping: %v", testDBError)
	}
	if err := dropAllTables(); err != nil {
		t.Fatalf("dropping tables: %v", err)
	}
	schema, err := os.ReadFile("../src/Install/default_tables.sql")
	if err != nil {
		t.Fatalf("reading schema: %v", err)
	}
	if _, err := schemaDB.Exec(string(schema)); err != nil {
		t.Fatalf("loading schema: %v", err)
	}
	if err := importPermissions("../src/Install/permissions.csv"); err != nil {
		t.Fatalf("importing permissions: %v", err)
	}
	// What startSite does before serving.
	if err := Services.InitEntityPermissions(testDB); err != nil {
		t.Fatalf("setting up entity permissions: %v", err)
	}
	return testDB
}

func dropAllTables() error {
	rows, err := schemaDB.Query("SELECT table_name FROM information_schema.tables WHERE table_schema = ?", testDBName)
	if err != nil {
		return fmt.Errorf("listing tables: %w", err)
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("scanning table name: %w", err)
		}
		tables = append(tables, "`"+name+"`")
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("listing tables: %w", err)
	}
	if len(tables) == 0 {
		return nil
	}
	_, err = schemaDB.Exec("SET FOREIGN_KEY_CHECKS = 0; DROP TABLE " + strings.Join(tables, ", ") + "; SET FOREIGN_KEY_CHECKS = 1;")
	return err
}

func importPermissions(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	records, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(records) < 2 {
		return fmt.Errorf("%s has no permission rows", path)
	}
	placeholders := make([]string, 0, len(records)-1)
	args := make([]interface{}, 0, 3*(len(records)-1))
	for _, rec := range records[1:] { // first row is the header
		placeholders = append(placeholders, "(?, ?, ?)")
		args = append(args, rec[0], rec[1], rec[2])
	}
	_, err = testDB.Exec("INSERT IGNORE INTO role_permission (role_id, type, permission) VALUES "+strings.Join(placeholders, ", "), args...)
	return err
}

// fixture is the shared starting point for handler tests: one user per role,
// a user without any role, and three subforums with different access rules.
type fixture struct {
	db *sql.DB

	member, guestUser, admin, noRole int

	// subA: roleUser holds every subforum permission (and roleGuest holds them
	// too, so the endpoint-role layer can be tested on its own).
	// subB: only roleAdmin holds subforum permissions.
	// subPrivate: private; access comes only from private_subforum_users.
	subA, subB, subPrivate int
}

var allSubforumPermissions = []string{
	"subforum_read", "subforum_post",
	"subforum_create_general_topic", "subforum_create_episode_topic", "subforum_create_character_topic",
	"subforum_create_wanted_character_topic",
	"subforum_edit_own_post", "subforum_edit_own_topic",
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{db: resetDB(t)}

	f.member = f.addUser(t, "member", roleUser)
	f.guestUser = f.addUser(t, "guest-role", roleGuest)
	f.admin = f.addUser(t, "admin", roleAdmin, roleUser)
	f.noRole = f.addUser(t, "no-role")

	category := f.insert(t, "INSERT INTO categories (name, position) VALUES ('Game', 1)")
	f.subA = f.insert(t, "INSERT INTO subforums (category_id, name, position) VALUES (?, 'Subforum A', 1)", category)
	f.subB = f.insert(t, "INSERT INTO subforums (category_id, name, position) VALUES (?, 'Subforum B', 2)", category)
	f.subPrivate = f.insert(t, "INSERT INTO subforums (category_id, name, position, is_private) VALUES (?, 'Private', 3, 1)", category)

	f.grantSubforum(t, roleUser, f.subA, allSubforumPermissions...)
	f.grantSubforum(t, roleGuest, f.subA, allSubforumPermissions...)
	f.grantSubforum(t, roleAdmin, f.subB, allSubforumPermissions...)
	f.grantSubforum(t, roleUser, f.subPrivate, allSubforumPermissions...)
	return f
}

const fixturePassword = "correct horse"

// bcrypt runs at cost 14 (about a second), so the fixture password is hashed once per run.
var fixturePasswordHash = sync.OnceValues(func() (string, error) {
	var u Entities.User
	err := u.HashPassword(fixturePassword)
	return u.Password, err
})

func (f *fixture) addUser(t *testing.T, username string, roles ...int) int {
	t.Helper()
	hash, err := fixturePasswordHash()
	if err != nil {
		t.Fatalf("hashing password: %v", err)
	}
	id := f.insert(t, "INSERT INTO users (username, password, date_registered) VALUES (?, ?, NOW())", username, hash)
	for _, role := range roles {
		f.exec(t, "INSERT INTO user_role (user_id, role_id) VALUES (?, ?)", id, role)
	}
	return id
}

func (f *fixture) grantSubforum(t *testing.T, roleID, subforumID int, perms ...string) {
	t.Helper()
	for _, p := range perms {
		f.exec(t, "INSERT INTO role_permission (role_id, type, permission) VALUES (?, 1, ?)", roleID, fmt.Sprintf("%s:%d", p, subforumID))
	}
}

func (f *fixture) addTopic(t *testing.T, subforumID, authorID int, topicType Entities.TopicType, name string) int {
	t.Helper()
	return f.insert(t, `INSERT INTO topics (subforum_id, name, author_user_id, date_created, date_last_post, status, type, post_number, last_post_author_user_id)
		VALUES (?, ?, ?, NOW(), NOW(), 0, ?, 0, ?)`, subforumID, name, authorID, topicType, authorID)
}

func (f *fixture) addPost(t *testing.T, topicID, authorID int, content string) int {
	t.Helper()
	return f.insert(t, "INSERT INTO posts (topic_id, author_user_id, content) VALUES (?, ?, ?)", topicID, authorID, content)
}

// addCharacter creates an active character with its sheet topic and main profile.
func (f *fixture) addCharacter(t *testing.T, subforumID, userID int, name string) (characterID, topicID int) {
	t.Helper()
	topicID = f.addTopic(t, subforumID, userID, Entities.CharacterSheetTopic, name)
	characterID = f.insert(t, "INSERT INTO character_base (user_id, name, topic_id, character_status) VALUES (?, ?, ?, ?)",
		userID, name, topicID, Entities.ActiveCharacter)
	f.exec(t, "INSERT INTO character_profile_base (character_id, user_id) VALUES (?, ?)", characterID, userID)
	return characterID, topicID
}

func (f *fixture) addNotification(t *testing.T, userID int) int {
	t.Helper()
	return f.insert(t, `INSERT INTO notifications (user_id, type, title, message, data) VALUES (?, 'mention', 'Mention', 'You were mentioned', ?)`,
		userID, `{"user_id": 1, "user_name": "author", "post_id": 1, "topic_id": 1, "topic_name": "Topic"}`)
}

func (f *fixture) insert(t *testing.T, query string, args ...interface{}) int {
	t.Helper()
	res, err := f.db.Exec(query, args...)
	if err != nil {
		t.Fatalf("fixture insert %q: %v", query, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("fixture insert id %q: %v", query, err)
	}
	return int(id)
}

func (f *fixture) exec(t *testing.T, query string, args ...interface{}) {
	t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		t.Fatalf("fixture exec %q: %v", query, err)
	}
}

func (f *fixture) count(t *testing.T, query string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

// do sends a request through a router wired like main.go. userID 0 sends no token.
func (f *fixture) do(t *testing.T, method, path string, userID int, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encoding body: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if userID != 0 {
		req.Header.Set("Authorization", "Bearer "+signToken(t, userID))
	}
	w := httptest.NewRecorder()
	newTestRouter(f.db).ServeHTTP(w, req)
	return w
}

func signToken(t *testing.T, userID int) string {
	t.Helper()
	claims := &Middlewares.Claims{
		UserID:           userID,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(Services.TokenKey(testDB))
	if err != nil {
		t.Fatalf("signing token: %v", err)
	}
	return token
}

// newTestRouter mirrors the middleware chain and paths that main.go uses for
// the endpoints under test.
func newTestRouter(db *sql.DB) *gin.Engine {
	r := gin.New()
	r.Use(Middlewares.Registered()...)
	r.Use(Middlewares.ErrorMiddleware())
	r.Use(Middlewares.FeatureFlagsMiddleware())

	public := r.Group("/")
	public.POST("/register", func(c *gin.Context) { Controllers.Register(c, db) })
	public.POST("/login", func(c *gin.Context) { Controllers.Login(c, db) })
	public.GET("/frontend-templates/runtime.js", func(c *gin.Context) { Controllers.GetRuntimeTemplatesScript(c, db) })
	public.GET("/locales", func(c *gin.Context) { Controllers.GetLocales(c, db) })
	public.GET("/locale/runtime.js", func(c *gin.Context) { Controllers.GetLocalesScript(c, db) })
	public.GET("/locale/translations/:code", func(c *gin.Context) { Controllers.GetLocaleTranslations(c, db) })
	public.POST("/external-app/post", func(c *gin.Context) { Controllers.ExternalAppPost(c, db) })
	public.GET("/user/list", func(c *gin.Context) { Controllers.GetUserList(c, db) })
	public.POST("/guest/activity", func(c *gin.Context) { Controllers.UpdateGuestLocation(c, db) })
	r.POST("/user/wipe", func(c *gin.Context) { Controllers.WipeOutMyUser(c, db) })

	authOnly := r.Group("/")
	authOnly.Use(Middlewares.AuthMiddleware(), Middlewares.UserLocaleMiddleware())
	Router.ApplyAuthOnly(Router.NewCustomRouter(authOnly))
	authOnly.GET("/admin/backup/files", Controllers.GetFilesArchiveStatus)
	authOnly.POST("/admin/backup/files", Controllers.GenerateFilesArchive)
	authOnly.GET("/admin/backup/files/download", Controllers.DownloadFilesArchive)

	optional := r.Group("/")
	optional.Use(Middlewares.OptionalAuthMiddleware(), Middlewares.UserLocaleMiddleware())
	optional.GET("/topic/get/:id", func(c *gin.Context) { Controllers.GetTopic(c, db) })
	optional.GET("/categories/home", func(c *gin.Context) { Controllers.GetHomeCategories(c, db) })
	optional.GET("/character/get/:id", func(c *gin.Context) { Controllers.GetCharacter(c, db) })
	optional.GET("/character-list", func(c *gin.Context) { Controllers.GetCharacterList(c, db) })
	optional.GET("/user/profile/:userID", func(c *gin.Context) { Controllers.GetUserProfile(c, db) })
	optional.GET("/user-masks/:userID", func(c *gin.Context) { Controllers.GetUserMasks(c, db) })
	optional.GET("/mask/:id", func(c *gin.Context) { Controllers.GetMask(c, db) })
	optional.GET("/character-profile/get/:id", func(c *gin.Context) { Controllers.GetCharacterProfile(c, db) })
	optional.POST("/post/create", func(c *gin.Context) { Controllers.CreatePost(c, db) })
	optional.GET("/topic-posts/:id", func(c *gin.Context) { Controllers.GetPostsByTopic(c, db) })
	optional.GET("/user-posts/:user_id", func(c *gin.Context) { Controllers.GetPostsByUser(c, db) })
	optional.GET("/character-posts/:character_id", func(c *gin.Context) { Controllers.GetPostsByCharacter(c, db) })
	optional.GET("/faction/:faction_id", func(c *gin.Context) { Controllers.GetFactionPage(c, db) })
	optional.GET("/episode-autocomplete/:term", func(c *gin.Context) { Controllers.GetEpisodeAutocomplete(c, db) })
	public.GET("/calendars", func(c *gin.Context) { Controllers.ListFreeFormatDateSettingOptions(c, db) })
	public.GET("/calendar/:id", func(c *gin.Context) { Controllers.GetFreeFormatDateSetting(c, db) })
	optional.GET("/faction/:faction_id/topics", func(c *gin.Context) { Controllers.ListFactionTopics(c, db) })
	optional.GET("/chronologies", func(c *gin.Context) { Controllers.ListChronologies(c, db) })
	optional.GET("/chronology/:id", func(c *gin.Context) { Controllers.GetChronology(c, db) })
	optional.GET("/chronology/:id/events", func(c *gin.Context) { Controllers.GetChronologyEvents(c, db) })
	optional.GET("/smiles", func(c *gin.Context) { Controllers.GetSmileTree(c, db) })
	optional.GET("/smiles/version", func(c *gin.Context) { Controllers.GetSmileVersion(c, db) })
	optional.GET("/active-users", func(c *gin.Context) { Controllers.GetActiveUsers(c) })
	optional.GET("/active-users/activity", func(c *gin.Context) { Controllers.GetActiveUserActivity(c, db) })
	optional.GET("/playlist/:id", func(c *gin.Context) { Controllers.GetPlaylist(c, db) })
	optional.GET("/associations/:entity_type/:entity_id", func(c *gin.Context) { Controllers.GetTargetAssociations(c, db) })

	protected := r.Group("/")
	protected.Use(Middlewares.AuthMiddleware(), Middlewares.PermissionsMiddleware(), Middlewares.UserLocaleMiddleware())
	protected.POST("/character/create", func(c *gin.Context) { Controllers.CreateCharacter(c, db) })
	protected.POST("/episode/create", func(c *gin.Context) { Controllers.CreateEpisode(c, db) })
	protected.POST("/faction/create", func(c *gin.Context) { Controllers.CreateFaction(c, db) })
	protected.POST("/character-profile/preview", func(c *gin.Context) { Controllers.PreviewCharacterProfile(c, db) })
	protected.POST("/character-profile/update/:id", func(c *gin.Context) { Controllers.CharacterProfileUpdate(c, db) })
	protected.POST("/mask/create", func(c *gin.Context) { Controllers.CreateMask(c, db) })
	protected.POST("/mask/update/:id", func(c *gin.Context) { Controllers.UpdateMask(c, db) })
	protected.POST("/mask/:id/avatar", func(c *gin.Context) { Controllers.UploadMaskAvatar(c, db) })
	protected.POST("/character-profile/:id/avatar", func(c *gin.Context) { Controllers.UploadCharacterProfileAvatar(c, db) })
	protected.POST("/user/update/:id", func(c *gin.Context) { Controllers.UpdateUserData(c, db) })
	protected.POST("/user/:user_id/avatar", func(c *gin.Context) { Controllers.UploadOtherUserAvatar(c, db) })
	protected.POST("/faction/update/:id", func(c *gin.Context) { Controllers.UpdateFactionById(c, db) })
	protected.GET("/faction-tree", func(c *gin.Context) { Controllers.GetFactionTree(c, db) })
	protected.GET("/factions/pending", func(c *gin.Context) { Controllers.GetPendingFactions(c, db) })
	protected.GET("/faction/delete/:id", func(c *gin.Context) { Controllers.DeleteFaction(c, db) })
	protected.GET("/faction/:faction_id/topic-candidates/:term", func(c *gin.Context) { Controllers.GetFactionTopicCandidates(c, db) })
	protected.POST("/faction/:faction_id/topics/add", func(c *gin.Context) { Controllers.LinkFactionTopic(c, db) })
	protected.POST("/faction/:faction_id/topics/delete/:topic_id", func(c *gin.Context) { Controllers.UnlinkFactionTopic(c, db) })
	protected.GET("/user-dashboard/create-permissions", func(c *gin.Context) { Controllers.GetDashboardCreatePermissions(c, db) })
	protected.GET("/user-dashboard/tabs", func(c *gin.Context) { Controllers.GetDashboardTabs(c, db) })
	protected.GET("/user-dashboard/episodes/:kind/:id/:group", func(c *gin.Context) { Controllers.GetDashboardEpisodes(c, db) })
	protected.GET("/user-dashboard/factions/:character_id", func(c *gin.Context) { Controllers.GetDashboardFactions(c, db) })
	protected.GET("/entity-access/:type/:id", func(c *gin.Context) { Controllers.GetEntityAccess(c, db) })
	protected.POST("/entity-access/:type/:id/grant", func(c *gin.Context) { Controllers.GrantEntityAccess(c, db) })
	protected.POST("/entity-access/delete/:id", func(c *gin.Context) { Controllers.RevokeEntityAccess(c, db) })
	protected.GET("/permission-matrix/get", func(c *gin.Context) { Controllers.GetPermissionMatrix(c, db) })
	protected.POST("/permission-matrix/update", func(c *gin.Context) { Controllers.UpdatePermissionMatrix(c, db) })
	protected.POST("/interactive-map/update/:id", func(c *gin.Context) { Controllers.UpdateInteractiveMap(c, db) })
	protected.POST("/interactive-map/delete/:id", func(c *gin.Context) { Controllers.DeleteInteractiveMap(c, db) })
	optional.GET("/interactive-map/:id", func(c *gin.Context) { Controllers.GetInteractiveMap(c, db) })
	protected.POST("/chronology/create", func(c *gin.Context) { Controllers.CreateChronology(c, db) })
	protected.POST("/chronology/update/:id", func(c *gin.Context) { Controllers.UpdateChronology(c, db) })
	protected.POST("/chronology/delete/:id", func(c *gin.Context) { Controllers.DeleteChronology(c, db) })
	protected.POST("/chronology/:id/event/create", func(c *gin.Context) { Controllers.CreateChronologyEvent(c, db) })
	protected.GET("/chronology/:id/episode-values/:episode_id", func(c *gin.Context) { Controllers.GetChronologyEpisodeValues(c, db) })
	protected.GET("/chronology/:id/event-groups", func(c *gin.Context) { Controllers.GetChronologyEventGroups(c, db) })
	protected.POST("/chronology-event/update/:id", func(c *gin.Context) { Controllers.UpdateChronologyEvent(c, db) })
	protected.POST("/chronology-event/delete/:id", func(c *gin.Context) { Controllers.DeleteChronologyEvent(c, db) })
	protected.GET("/playlists/mine", func(c *gin.Context) { Controllers.ListMyPlaylists(c, db) })
	protected.POST("/playlist/create", func(c *gin.Context) { Controllers.CreatePlaylist(c, db) })
	protected.POST("/playlist/update/:id", func(c *gin.Context) { Controllers.UpdatePlaylist(c, db) })
	protected.POST("/playlist/delete/:id", func(c *gin.Context) { Controllers.DeletePlaylist(c, db) })
	protected.POST("/playlist/:id/entry/create", func(c *gin.Context) { Controllers.CreatePlaylistEntries(c, db) })
	protected.POST("/playlist-entry/update/:id", func(c *gin.Context) { Controllers.UpdatePlaylistEntry(c, db) })
	protected.POST("/playlist-entry/delete/:id", func(c *gin.Context) { Controllers.DeletePlaylistEntry(c, db) })
	protected.POST("/playlist-entry/move/:id", func(c *gin.Context) { Controllers.MovePlaylistEntry(c, db) })
	protected.POST("/association/create", func(c *gin.Context) { Controllers.CreateAssociation(c, db) })
	protected.POST("/association/approve/:id", func(c *gin.Context) { Controllers.ApproveAssociation(c, db) })
	protected.POST("/association/decline/:id", func(c *gin.Context) { Controllers.DeclineAssociation(c, db) })
	protected.POST("/association/delete/:id", func(c *gin.Context) { Controllers.DeleteAssociation(c, db) })
	protected.POST("/wanted-character/create", func(c *gin.Context) { Controllers.CreateWantedCharacter(c, db) })
	protected.POST("/post/update/:id", func(c *gin.Context) { Controllers.UpdatePost(c, db) })
	protected.POST("/post-draft/create", func(c *gin.Context) { Controllers.CreatePostDraft(c, db) })
	protected.POST("/post-draft/update/:id", func(c *gin.Context) { Controllers.UpdatePostDraft(c, db) })
	protected.POST("/topic/update/:id", func(c *gin.Context) { Controllers.UpdateTopic(c, db) })
	protected.POST("/topic/delete/:id", func(c *gin.Context) { Controllers.DeleteTopic(c, db) })
	protected.POST("/post/delete/:id", func(c *gin.Context) { Controllers.DeletePost(c, db) })
	protected.POST("/admin/topics/delete", func(c *gin.Context) { Controllers.BatchDeleteTopics(c, db) })
	protected.GET("/admin/disk-usage", func(c *gin.Context) { Controllers.GetDiskUsage(c) })
	protected.POST("/admin/sonic/catchup/:bucket", func(c *gin.Context) { Controllers.CatchUpSonicBucket(c, db) })
	protected.POST("/admin/sonic/rebuild/:bucket", func(c *gin.Context) { Controllers.RebuildSonicBucket(c, db) })
	protected.POST("/topic/create", func(c *gin.Context) { Controllers.CreateTopic(c, db) })
	protected.POST("/lore-topic/create", func(c *gin.Context) { Controllers.CreateLoreTopic(c, db) })
	protected.GET("/notifications/unread", func(c *gin.Context) { Controllers.GetUnreadNotifications(c, db) })
	protected.POST("/notifications/dismiss/:id", func(c *gin.Context) { Controllers.DismissNotification(c, db) })
	protected.GET("/ai-chat/history", func(c *gin.Context) { MCP.GetAIChatHistory(c, db) })
	protected.POST("/ai-chat/clear", func(c *gin.Context) { MCP.ClearAIContext(c) })
	protected.GET("/characters/archiving-warnings", func(c *gin.Context) { Controllers.GetArchivingWarnings(c, db) })
	protected.POST("/currency/user/:user_id/transactions/add", func(c *gin.Context) { Features.AddUserCurrencyTransactionHandler(c, db) })
	protected.GET("/admin/locale/:id/download/frontend", func(c *gin.Context) { Controllers.DownloadFrontEndLocaleFile(c, db) })
	protected.GET("/admin/locale/:id/download/backend", func(c *gin.Context) { Controllers.DownloadBackEndLocaleFile(c, db) })
	protected.POST("/admin/locale/upload", func(c *gin.Context) { Controllers.UploadLocale(c, db) })
	protected.POST("/admin/locale/:id/reupload", func(c *gin.Context) { Controllers.ReuploadLocaleFiles(c, db) })
	protected.POST("/admin/locale/:id/install", func(c *gin.Context) { Controllers.InstallLocale(c, db) })
	protected.POST("/admin/locale/:id/uninstall", func(c *gin.Context) { Controllers.UninstallLocale(c, db) })
	protected.POST("/admin/locale/:id/delete", func(c *gin.Context) { Controllers.DeleteLocale(c, db) })
	protected.GET("/admin/frontend-templates/components", func(c *gin.Context) { Controllers.GetFrontendComponents(c, db) })
	protected.GET("/admin/frontend-templates/designs/*name", func(c *gin.Context) { Controllers.GetFrontendTemplateDesigns(c, db) })
	protected.GET("/admin/frontend-templates/design/:id/versions", func(c *gin.Context) { Controllers.GetFrontendTemplateDesignVersions(c, db) })
	protected.POST("/admin/frontend-templates/design/create", func(c *gin.Context) { Controllers.CreateFrontendTemplateDesign(c, db) })
	protected.POST("/admin/frontend-templates/design/:id/rename", func(c *gin.Context) { Controllers.RenameFrontendTemplateDesign(c, db) })
	protected.GET("/admin/frontend-templates/component/version/:id", func(c *gin.Context) { Controllers.GetFrontendComponentVersion(c, db) })
	protected.POST("/admin/frontend-templates/component/save", func(c *gin.Context) { Controllers.SaveFrontendComponentTemplate(c, db) })
	protected.POST("/admin/frontend-templates/component/:id/publish", func(c *gin.Context) { Controllers.PublishFrontendComponentTemplate(c, db) })
	protected.POST("/admin/frontend-templates/component/unpublish/*name", func(c *gin.Context) { Controllers.UnpublishFrontendComponentTemplate(c, db) })
	protected.POST("/post-reaction/create", func(c *gin.Context) { Controllers.ReactToPost(c, db) })
	protected.POST("/post-reaction/delete", func(c *gin.Context) { Controllers.RemovePostReaction(c, db) })
	protected.POST("/smile/upload", func(c *gin.Context) { Controllers.UploadUserSmile(c, db) })
	protected.GET("/smile/delete/:id", func(c *gin.Context) { Controllers.DeleteUserSmile(c, db) })
	protected.GET("/admin/smile/list", func(c *gin.Context) { Controllers.GetSmileList(c, db) })
	protected.POST("/admin/smile/update-category/:id", func(c *gin.Context) { Controllers.UpdateCategoryId(c, db) })
	protected.POST("/smile/order", func(c *gin.Context) { Controllers.SetSmileOrder(c, db) })
	protected.POST("/admin/smile/upload", func(c *gin.Context) { Controllers.UploadSmile(c, db) })
	protected.GET("/admin/smile/delete/:id", func(c *gin.Context) { Controllers.DeleteSmile(c, db) })
	protected.POST("/admin/smile-category/create", func(c *gin.Context) { Controllers.CreateSmileCategory(c, db) })
	protected.POST("/admin/smile-category/update/:id", func(c *gin.Context) { Controllers.UpdateSmileCategory(c, db) })
	protected.GET("/admin/smile-category/delete/:id", func(c *gin.Context) { Controllers.DeleteSmileCategory(c, db) })
	protected.POST("/episode/deactivate/:id", func(c *gin.Context) { Controllers.DeactivateEpisode(c, db) })
	protected.POST("/episode/:id/status", func(c *gin.Context) { Controllers.UpdateEpisodeStatus(c, db) })
	protected.POST("/episode/activate/:id", func(c *gin.Context) { Controllers.ActivateEpisode(c, db) })
	protected.POST("/wanted-character/deactivate/:id", func(c *gin.Context) { Controllers.DeactivateWantedCharacter(c, db) })
	protected.POST("/wanted-character/activate/:id", func(c *gin.Context) { Controllers.ActivateWantedCharacter(c, db) })
	protected.POST("/character/decline/:id", func(c *gin.Context) { Controllers.DeclineCharacter(c, db) })
	protected.POST("/character/accept/:id", func(c *gin.Context) { Controllers.AcceptCharacter(c, db) })
	protected.POST("/character/activate/:id", func(c *gin.Context) { Controllers.ActivateCharacter(c, db) })
	protected.POST("/character/deactivate/:id", func(c *gin.Context) { Controllers.DeactivateCharacter(c, db) })
	protected.POST("/character/update/:id", func(c *gin.Context) { Controllers.UpdateCharacter(c, db) })
	protected.POST("/wanted-character/update/:id", func(c *gin.Context) { Controllers.UpdateWantedCharacter(c, db) })
	protected.POST("/episode/update/:id", func(c *gin.Context) { Controllers.UpdateEpisode(c, db) })
	protected.GET("/character/:id/wanted-reclaim", func(c *gin.Context) { Controllers.GetCharacterWantedReclaim(c, db) })
	protected.POST("/user/archive", func(c *gin.Context) { Controllers.ArchiveAccount(c, db) })
	protected.POST("/admin/user/ban/:id", func(c *gin.Context) { Controllers.BanUser(c, db) })
	protected.POST("/admin/user/reactivate/:id", func(c *gin.Context) { Controllers.ReactivateUser(c, db) })
	protected.POST("/admin/user/delete/:id", func(c *gin.Context) { Controllers.AdminWipeUser(c, db) })
	protected.GET("/admin/workflow/list", func(c *gin.Context) { Controllers.AdminListWorkflows(c, db) })
	protected.POST("/admin/workflow/create", func(c *gin.Context) { Controllers.AdminCreateWorkflow(c, db) })
	protected.POST("/admin/workflow/update/:id", func(c *gin.Context) { Controllers.AdminUpdateWorkflow(c, db) })
	protected.POST("/global-settings/update", func(c *gin.Context) { Controllers.UpdateGlobalSettings(c, db) })
	protected.GET("/direct-chats", func(c *gin.Context) { Controllers.GetDirectChatList(c, db) })
	protected.DELETE("/admin/workflow/delete/:id", func(c *gin.Context) { Controllers.AdminDeleteWorkflow(c, db) })
	return r
}

func expectStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Errorf("expected status %d, got %d. Body: %s", want, w.Code, w.Body.String())
	}
}
