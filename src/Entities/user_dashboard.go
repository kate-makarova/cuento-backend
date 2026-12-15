package Entities

import "time"

type DashboardTabKind string

const (
	DashboardCharacterTab DashboardTabKind = "character"
	DashboardMaskTab      DashboardTabKind = "mask"
)

// DashboardTab is one tab of the user dashboard: an active character, or a mask in an active scene.
type DashboardTab struct {
	Kind   DashboardTabKind `json:"kind"`
	Id     int64            `json:"id"`
	Name   string           `json:"name"`
	Avatar *string          `json:"avatar"`
}

// DashboardEpisode is a scene shown on the dashboard, with whether the viewer has unread posts in it.
type DashboardEpisode struct {
	EpisodeId              int64         `json:"episode_id"`
	TopicId                int64         `json:"topic_id"`
	Name                   string        `json:"name"`
	Status                 EpisodeStatus `json:"status"`
	DateLastPost           *time.Time    `json:"-"`
	DateLastPostLocalized  *string       `json:"date_last_post_localized"`
	LastPostAuthorUsername *string       `json:"last_post_author_username"`
	NotViewed              bool          `json:"not_viewed"`
}

// DashboardTopic is a general or lore topic linked to a faction, with whether the viewer has unread posts in it.
type DashboardTopic struct {
	TopicId               int64      `json:"topic_id"`
	Name                  string     `json:"name"`
	Type                  TopicType  `json:"type"`
	DateLastPost          *time.Time `json:"-"`
	DateLastPostLocalized *string    `json:"date_last_post_localized"`
	NotViewed             bool       `json:"not_viewed"`
}

// SubforumCreatePermissions says which kinds of topics the user may create in one subforum.
type SubforumCreatePermissions struct {
	SubforumId      int  `json:"subforum_id"`
	General         bool `json:"general"`
	Episode         bool `json:"episode"`
	Character       bool `json:"character"`
	WantedCharacter bool `json:"wanted_character"`
	Lore            bool `json:"lore"`
}

// DashboardArc is an active plot arc of a faction. The scene counts only include scenes the viewer can read.
type DashboardArc struct {
	Id          int      `json:"id"`
	Title       string   `json:"title"`
	Description *string  `json:"description"`
	ImageURL    *string  `json:"image_url"`
	TotalScenes int      `json:"total_scenes"`
	OpenScenes  int      `json:"open_scenes"`
	GameMasters []string `json:"game_masters"`
}

// DashboardFaction is one of a character's factions with its active arcs, its scenes created since the viewer's
// previous login and its linked topics.
type DashboardFaction struct {
	Id          int                `json:"id"`
	Name        string             `json:"name"`
	Icon        *string            `json:"icon"`
	Arcs        []DashboardArc     `json:"arcs"`
	NewEpisodes []DashboardEpisode `json:"new_episodes"`
	Topics      []DashboardTopic   `json:"topics"`
}
