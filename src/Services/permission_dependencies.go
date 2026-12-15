package Services

// The endpoint permissions that subforum permissions and entity actions need to be usable: a
// role may hold "create scene topics" in a subforum, but without the /episode/create endpoint
// permission the request is refused before the subforum is checked. The admin permission page
// ticks these endpoints along with the permission and warns when one is unticked while still
// needed. Only endpoints behind the permission check are listed: reads go through optional-auth
// routes and need none.

// PermissionDependencies maps subforum permissions (bare keys, without the subforum id) and
// entity actions (entity type -> action) to the endpoint paths they need.
type PermissionDependencies struct {
	Subforum map[string][]string            `json:"subforum"`
	Entity   map[string]map[string][]string `json:"entity"`
}

var (
	topicUpdateEndpoints = []string{"/topic/update/:id", "/lore-topic/update/:id"}
	postUpdateEndpoints  = []string{"/post/update/:id"}
	postDeleteEndpoints  = []string{"/post/delete/:id"}
	topicDeleteEndpoints = []string{"/topic/delete/:id"}
)

var subforumEndpointDependencies = map[string][]string{
	"subforum_create_general_topic":          {"/topic/create"},
	"subforum_create_episode_topic":          {"/episode/create", "/episode/preview"},
	"subforum_create_character_topic":        {"/character/create", "/character/preview"},
	"subforum_create_wanted_character_topic": {"/wanted-character/create", "/wanted-character/preview"},
	"subforum_create_lore_topic":             {"/lore-topic/create"},
	"subforum_delete_topic":                  topicDeleteEndpoints,
	"subforum_delete_others_topic":           topicDeleteEndpoints,
	"subforum_edit_own_post":                 postUpdateEndpoints,
	"subforum_edit_others_post":              postUpdateEndpoints,
	"subforum_edit_own_topic":                topicUpdateEndpoints,
	"subforum_edit_others_topic":             topicUpdateEndpoints,
	"subforum_delete_own_post":               postDeleteEndpoints,
	"subforum_delete_others_post":            postDeleteEndpoints,
}

// entityAccessEndpoints serve the access panel; manage_access on every type needs them.
var entityAccessEndpoints = []string{"/entity-access/:type/:id", "/entity-access/:type/:id/grant", "/entity-access/delete/:id"}

var entityEndpointDependencies = map[string]map[string][]string{
	EntityChronology: {
		ActionCreate: {"/chronology/create"},
		ActionEdit: {"/chronology/update/:id", "/chronology/:id/event-groups", "/chronology/:id/event/create",
			"/chronology-event/update/:id", "/chronology-event/delete/:id", "/chronology/:id/episode-values/:episode_id"},
		ActionDelete: {"/chronology/delete/:id"},
	},
	EntityPlaylist: {
		ActionCreate: {"/playlist/create"},
		ActionEdit: {"/playlist/update/:id", "/playlist/:id/entry/create", "/playlist-entry/update/:id",
			"/playlist-entry/delete/:id", "/playlist-entry/move/:id"},
		ActionDelete: {"/playlist/delete/:id"},
	},
	EntityMap: {
		ActionEdit:   {"/interactive-map/update/:id"},
		ActionDelete: {"/interactive-map/delete/:id"},
	},
	EntityFaction: {
		ActionCreate: {"/faction/create"},
		ActionEdit: {"/faction/update/:id", "/faction-tree",
			"/faction/:faction_id/topic-candidates/:term", "/faction/:faction_id/topics/add", "/faction/:faction_id/topics/delete/:topic_id"},
		ActionDelete:  {"/faction/delete/:id"},
		ActionApprove: {"/faction/update/:id", "/factions/pending"},
	},
	EntityCharacter: {
		ActionEditSheet:    {"/character/update/:id", "/character/:id/avatar"},
		ActionAccept:       {"/character/accept/:id", "/character/decline/:id", "/character/pending/:id"},
		ActionChangeStatus: {"/character/activate/:id", "/character/deactivate/:id"},
	},
	EntityCharacterProfile: {
		ActionEdit: {"/character-profile/update/:id", "/character-profile/:id/avatar", "/character-profile/preview"},
	},
	EntityMask: {
		ActionCreate: {"/mask/create"},
		ActionEdit:   {"/mask/update/:id", "/mask/:id/avatar"},
	},
	EntityWantedCharacter: {
		ActionEdit:         {"/wanted-character/update/:id"},
		ActionChangeStatus: {"/wanted-character/activate/:id", "/wanted-character/deactivate/:id"},
	},
	EntityEpisode: {
		ActionEditHeader:   {"/episode/update/:id"},
		ActionChangeStatus: {"/episode/activate/:id", "/episode/deactivate/:id"},
	},
}

// GetPermissionDependencies returns the endpoints each subforum permission and entity action
// needs, with the access panel endpoints added to manage_access of every entity type.
func GetPermissionDependencies() PermissionDependencies {
	entity := make(map[string]map[string][]string, len(EntityCatalogue))
	for _, def := range EntityCatalogue {
		actions := map[string][]string{ActionManageAccess: entityAccessEndpoints}
		for action, endpoints := range entityEndpointDependencies[def.Type] {
			actions[action] = endpoints
		}
		entity[def.Type] = actions
	}
	return PermissionDependencies{Subforum: subforumEndpointDependencies, Entity: entity}
}
