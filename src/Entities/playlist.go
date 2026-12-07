package Entities

// Playlist is a named, ordered list of mp3 links owned by one user.
type Playlist struct {
	Id        int             `json:"id"`
	Name      string          `json:"name"`
	CreatedBy int             `json:"created_by"`
	OwnerName string          `json:"owner_name"`
	Entries   []PlaylistEntry `json:"entries"`
	CanEdit   bool            `json:"can_edit"`
}

// PlaylistEntry is one track: a direct audio file (SourceSite nil) or a streaming service link.
// PlayerHtml is the player as a post renders the same [audio] tag.
type PlaylistEntry struct {
	Id         int     `json:"id"`
	Title      *string `json:"title"`
	Url        string  `json:"url"`
	SourceSite *string `json:"source_site"`
	Position   int     `json:"position"`
	PlayerHtml string  `json:"player_html"`
}

// MyPlaylist is a playlist as the owner's "My playlists" page lists it, with every
// association whatever its status.
type MyPlaylist struct {
	Id           int                   `json:"id"`
	Name         string                `json:"name"`
	EntryCount   int                   `json:"entry_count"`
	Associations []PlaylistAssociation `json:"associations"`
}

// PlaylistAssociation links a playlist to a character, a wanted character or an episode.
// TopicId is the topic the entity's page lives in (episodes and wanted characters).
type PlaylistAssociation struct {
	Id            int     `json:"id"`
	PlaylistId    int     `json:"playlist_id"`
	PlaylistName  string  `json:"playlist_name"`
	PlaylistOwner string  `json:"playlist_owner"`
	EntityType    string  `json:"entity_type"`
	EntityId      int     `json:"entity_id"`
	EntityName    string  `json:"entity_name"`
	TopicId       *int    `json:"topic_id"`
	Status        string  `json:"status"`
	ProposedBy    *string `json:"proposed_by,omitempty"`
	CanRemove     bool    `json:"can_remove"`
}

const (
	PlaylistTargetCharacter       = "character"
	PlaylistTargetWantedCharacter = "wanted_character"
	PlaylistTargetEpisode         = "episode"

	AssociationPending  = "pending"
	AssociationApproved = "approved"
	AssociationDeclined = "declined"
)
