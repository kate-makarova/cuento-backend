package Services

import "cuento-backend/src/Entities"

// Entity permissions: who may do what to chronologies, playlists, maps, factions and masks, and
// to the sheets and profiles of characters, wanted characters and scenes (whose topics live in
// subforums: acting on those also needs subforum_read there). Grants go to a role, a user, a character or a faction, for
// every entity of a type (scope all), for the subject's own entities (scope own) or for one
// entity (scope one). Grants only add rights. Topic, post and subforum rights stay in
// role_permission and are not covered here.

const (
	EntityChronology = "chronology"
	EntityPlaylist   = "playlist"
	EntityMap        = "map"
	EntityFaction    = "faction"
	// Topic-backed entities: their sheet or header, not the topic's posts.
	EntityCharacter       = "character"
	EntityWantedCharacter = "wanted_character"
	EntityEpisode         = "episode"
	// A character's profile (character_profile_base row of a character), keyed by profile id; it
	// belongs to the character's player and lives in the subforum of the character's sheet.
	EntityCharacterProfile = "character_profile"
	// A mask (character_profile_base row with is_mask), keyed by its id; not in any subforum.
	EntityMask = "mask"
)

const (
	ActionCreate       = "create"
	ActionEdit         = "edit"
	ActionDelete       = "delete"
	ActionApprove      = "approve"
	ActionManageAccess = "manage_access"
	ActionEditSheet    = "edit_sheet"
	ActionEditHeader   = "edit_header"
	ActionAccept       = "accept" // accept, decline or return a character to pending
	ActionChangeStatus = "change_status"
)

const (
	ScopeAll = "all"
	ScopeOwn = "own"
	ScopeOne = "one"
)

const (
	SubjectRole      = "role"
	SubjectUser      = "user"
	SubjectCharacter = "character"
	SubjectFaction   = "faction"
)

const (
	roleGuest = 1
	roleUser  = 2
	roleAdmin = 3
)

// EntityTypeDef describes one entity type: its actions and whether its entities have an owner
// (an owner makes scope own meaningful).
type EntityTypeDef struct {
	Type     string
	HasOwner bool
	Actions  []string
}

// EntityCatalogue lists every entity type in the order the admin page shows them.
var EntityCatalogue = []EntityTypeDef{
	{Type: EntityChronology, HasOwner: true, Actions: []string{ActionCreate, ActionEdit, ActionDelete, ActionManageAccess}},
	{Type: EntityPlaylist, HasOwner: true, Actions: []string{ActionCreate, ActionEdit, ActionDelete, ActionManageAccess}},
	{Type: EntityMap, HasOwner: true, Actions: []string{ActionEdit, ActionDelete, ActionManageAccess}},
	{Type: EntityFaction, HasOwner: false, Actions: []string{ActionCreate, ActionEdit, ActionDelete, ActionApprove, ActionManageAccess}},
	{Type: EntityCharacter, HasOwner: true, Actions: []string{ActionEditSheet, ActionAccept, ActionChangeStatus, ActionManageAccess}},
	{Type: EntityCharacterProfile, HasOwner: true, Actions: []string{ActionEdit, ActionManageAccess}},
	{Type: EntityMask, HasOwner: true, Actions: []string{ActionCreate, ActionEdit, ActionManageAccess}},
	{Type: EntityWantedCharacter, HasOwner: true, Actions: []string{ActionEdit, ActionChangeStatus, ActionManageAccess}},
	{Type: EntityEpisode, HasOwner: true, Actions: []string{ActionEditHeader, ActionChangeStatus, ActionManageAccess}},
}

// typeLevelActions apply to an entity type as a whole, so they can only be granted with scope all.
var typeLevelActions = map[string]bool{ActionCreate: true}

var entitySubjectTypes = map[string]bool{SubjectRole: true, SubjectUser: true, SubjectCharacter: true, SubjectFaction: true}

// EntityTypeByName returns the catalogue entry of entityType.
func EntityTypeByName(entityType string) (EntityTypeDef, bool) {
	for _, def := range EntityCatalogue {
		if def.Type == entityType {
			return def, true
		}
	}
	return EntityTypeDef{}, false
}

func (d EntityTypeDef) hasAction(action string) bool {
	for _, a := range d.Actions {
		if a == action {
			return true
		}
	}
	return false
}

// ValidScope reports whether action may be granted with scope on this entity type.
func (d EntityTypeDef) ValidScope(action, scope string) bool {
	if !d.hasAction(action) {
		return false
	}
	switch scope {
	case ScopeAll:
		return true
	case ScopeOwn:
		return d.HasOwner && !typeLevelActions[action]
	case ScopeOne:
		return !typeLevelActions[action]
	}
	return false
}

// RoleEntityGrant is a grant to a role for all entities of a type or for the role members' own
// ones: what the admin permission matrix edits.
type RoleEntityGrant struct {
	RoleID     int    `json:"role_id"`
	EntityType string `json:"entity_type"`
	Action     string `json:"action"`
	Scope      string `json:"scope"`
}

// ownerAndAdminGrants grants actions to role 2 with scope own and to admins with scope all.
func ownerAndAdminGrants(entityType string, actions ...string) []RoleEntityGrant {
	var grants []RoleEntityGrant
	for _, a := range actions {
		grants = append(grants,
			RoleEntityGrant{RoleID: roleUser, EntityType: entityType, Action: a, Scope: ScopeOwn},
			RoleEntityGrant{RoleID: roleAdmin, EntityType: entityType, Action: a, Scope: ScopeAll})
	}
	return grants
}

func adminGrants(entityType string, actions ...string) []RoleEntityGrant {
	var grants []RoleEntityGrant
	for _, a := range actions {
		grants = append(grants, RoleEntityGrant{RoleID: roleAdmin, EntityType: entityType, Action: a, Scope: ScopeAll})
	}
	return grants
}

func createGrants(entityType string, roles ...int) []RoleEntityGrant {
	var grants []RoleEntityGrant
	for _, r := range roles {
		grants = append(grants, RoleEntityGrant{RoleID: r, EntityType: entityType, Action: ActionCreate, Scope: ScopeAll})
	}
	return grants
}

// defaultEntityGrants are the role grants a forum starts with, per entity type.
func defaultEntityGrants(entityType string) []RoleEntityGrant {
	switch entityType {
	case EntityChronology, EntityPlaylist:
		return append(createGrants(entityType, roleUser, roleAdmin),
			ownerAndAdminGrants(entityType, ActionEdit, ActionDelete, ActionManageAccess)...)
	case EntityMap:
		return ownerAndAdminGrants(entityType, ActionEdit, ActionDelete, ActionManageAccess)
	case EntityFaction:
		return adminGrants(entityType, ActionCreate, ActionEdit, ActionDelete, ActionApprove, ActionManageAccess)
	case EntityCharacter:
		return append(ownerAndAdminGrants(entityType, ActionEditSheet, ActionChangeStatus, ActionManageAccess),
			adminGrants(entityType, ActionAccept)...)
	case EntityCharacterProfile:
		return ownerAndAdminGrants(entityType, ActionEdit, ActionManageAccess)
	case EntityMask:
		return append(createGrants(entityType, roleUser, roleAdmin),
			ownerAndAdminGrants(entityType, ActionEdit, ActionManageAccess)...)
	case EntityWantedCharacter:
		return ownerAndAdminGrants(entityType, ActionEdit, ActionChangeStatus, ActionManageAccess)
	case EntityEpisode:
		return ownerAndAdminGrants(entityType, ActionEditHeader, ActionChangeStatus, ActionManageAccess)
	}
	return nil
}

// legacyEntityPermission maps a permission used before entity permissions to the grants that
// replace it: a type-3 role_permission key, or, with TopicType set, a subforum permission
// (subforum_edit_own_topic / subforum_edit_others_topic) held on any subforum that has topics of
// that type. Subforum permissions keep their topic meaning and are not removed.
type legacyEntityPermission struct {
	Key       string
	Actions   []string
	Scope     string
	TopicType Entities.TopicType
}

// fromSubforums reports whether the legacy key is a subforum permission.
func (l legacyEntityPermission) fromSubforums() bool { return l.TopicType != Entities.GeneralTopic }

var legacyEntityPermissions = map[string][]legacyEntityPermission{
	EntityChronology: {
		{"create_chronology", []string{ActionCreate}, ScopeAll, 0},
		{"edit_own_chronology", []string{ActionEdit, ActionDelete, ActionManageAccess}, ScopeOwn, 0},
		{"edit_others_chronology", []string{ActionEdit, ActionDelete, ActionManageAccess}, ScopeAll, 0},
	},
	EntityPlaylist: {
		{"create_playlist", []string{ActionCreate}, ScopeAll, 0},
		{"edit_own_playlist", []string{ActionEdit, ActionDelete, ActionManageAccess}, ScopeOwn, 0},
		{"edit_others_playlist", []string{ActionEdit, ActionDelete, ActionManageAccess}, ScopeAll, 0},
	},
	EntityMap: {
		{"edit_others_maps", []string{ActionEdit, ActionDelete, ActionManageAccess}, ScopeAll, 0},
	},
	EntityCharacter: {
		{"subforum_edit_own_topic", []string{ActionEditSheet}, ScopeOwn, Entities.CharacterSheetTopic},
		{"subforum_edit_others_topic", []string{ActionEditSheet}, ScopeAll, Entities.CharacterSheetTopic},
	},
	EntityCharacterProfile: {
		{"edit_others_character_profiles", []string{ActionEdit}, ScopeAll, 0},
	},
	EntityMask: {
		{"edit_others_masks", []string{ActionEdit}, ScopeAll, 0},
	},
	EntityWantedCharacter: {
		{"subforum_edit_own_topic", []string{ActionEdit}, ScopeOwn, Entities.WantedCharacterTopic},
		{"subforum_edit_others_topic", []string{ActionEdit}, ScopeAll, Entities.WantedCharacterTopic},
	},
	EntityEpisode: {
		{"subforum_edit_own_topic", []string{ActionEditHeader}, ScopeOwn, Entities.EpisodeTopic},
		{"subforum_edit_others_topic", []string{ActionEditHeader}, ScopeAll, Entities.EpisodeTopic},
	},
}

func EntityTypeLabelKey(entityType string) string { return "permission.entity." + entityType }
func EntityActionLabelKey(action string) string   { return "permission.entity_action." + action }
