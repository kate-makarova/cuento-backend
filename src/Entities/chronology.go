package Entities

// Chronology is a timeline of events dated in one free-format calendar. Its episode
// field settings name the episode header fields that linked events take their date
// and description from.
type Chronology struct {
	Id                      int     `json:"id"`
	Title                   string  `json:"title"`
	FactionId               *int    `json:"faction_id"`
	FactionName             *string `json:"faction_name"`
	FreeFormatDateId        int     `json:"free_format_date_id"`
	EpisodeDateField        *string `json:"episode_date_field"`
	EpisodeDescriptionField *string `json:"episode_description_field"`
	CreatedBy               int     `json:"created_by"`
	CanEdit                 bool    `json:"can_edit"`
}

type ChronologyListItem struct {
	Id          int     `json:"id"`
	Title       string  `json:"title"`
	FactionId   *int    `json:"faction_id"`
	FactionName *string `json:"faction_name"`
}

// ChronologyEvent is an event as the timeline shows it. Title, DateText, DescriptionHtml
// and Characters are the displayed values, which for an event linked to an episode come
// from the episode where it provides them (unless OverrideDescription puts the event's own
// description first). ManualDate and ManualDescription are the values stored on the event
// itself, for the edit form. An event group holds Children, nested up to three levels deep.
type ChronologyEvent struct {
	Id                     int64                  `json:"id"`
	EpisodeId              *int64                 `json:"episode_id"`
	TopicId                *int64                 `json:"topic_id"`
	Title                  string                 `json:"title"`
	DateText               string                 `json:"date_text"`
	DescriptionHtml        string                 `json:"description_html"`
	Characters             []ShortCharacter       `json:"characters"`
	ManualDate             map[string]interface{} `json:"manual_date"`
	ManualDescription      *string                `json:"manual_description"`
	DateFromEpisode        bool                   `json:"date_from_episode"`
	DescriptionFromEpisode bool                   `json:"description_from_episode"`
	OverrideDescription    bool                   `json:"override_description"`
	IsEventGroup           bool                   `json:"is_event_group"`
	ParentEventGroup       *int64                 `json:"parent_event_group"`
	Level                  int                    `json:"level"`
	Children               []ChronologyEvent      `json:"children"`
}

// ChronologyEventGroup is an event group as the event form offers it for a parent.
type ChronologyEventGroup struct {
	Id               int64  `json:"id"`
	Title            string `json:"title"`
	Level            int    `json:"level"`
	ParentEventGroup *int64 `json:"parent_event_group"`
}
