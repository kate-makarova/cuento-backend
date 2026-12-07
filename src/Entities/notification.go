package Entities

import (
	"encoding/json"
	"time"
)

type NotificationBase struct {
	Id                   int       `json:"id"`
	UserId               int       `json:"user_id"`
	Type                 string    `json:"type"`
	Title                string    `json:"title"`
	Message              string    `json:"message"`
	DateCreated          time.Time `json:"date_created"`
	DateCreatedLocalized string    `json:"date_created_localized,omitempty"`
	IsRead               bool      `json:"is_read"`
}

type MentionNotification struct {
	NotificationBase
	Data NotificationMention `json:"data"`
}

type GameNotification struct {
	NotificationBase
	Data NotificationGame `json:"data"`
}

type SystemNotification struct {
	NotificationBase
	Data NotificationSystem `json:"data"`
}

type AccountUpdateNotification struct {
	NotificationBase
	Data NotificationAccountUpdate `json:"data"`
}

type DirectMessageNotification struct {
	NotificationBase
	Data NotificationDirectMessage `json:"data"`
}

type NotificationMention struct {
	UserId        int     `json:"user_id"`
	UserName      string  `json:"user_name"`
	CharacterId   *int    `json:"character_id"`
	CharacterName *string `json:"character_name"`
	PostId        int     `json:"post_id"`
	TopicId       int     `json:"topic_id"`
	TopicName     string  `json:"topic_name"`
}

type NotificationGame struct {
	TopicId           int    `json:"topic_id"`
	TopicName         string `json:"topic_name"`
	PostId            int    `json:"post_id"`
	Type              string `json:"type"`
	UserCharacterId   int    `json:"user_character_id"`
	UserCharacterName string `json:"user_character_name"`
	CharacterId       int    `json:"character_id"`
	CharacterName     string `json:"character_name"`
}

type NotificationSystem struct {
	TopicId int `json:"topic_id"`
}

type NotificationAutoArchiving struct {
	CharacterId   int    `json:"character_id"`
	CharacterName string `json:"character_name"`
	DaysLeft      *int   `json:"days_left,omitempty"`
}

type AutoArchivingNotification struct {
	NotificationBase
	Data NotificationAutoArchiving `json:"data"`
}

type NotificationAccountUpdate struct {
	IncomeTypeKey string  `json:"income_type_key"`
	Amount        int     `json:"amount"`
	TotalAmount   int     `json:"total_amount"`
	PostId        int     `json:"post_id"`
	TopicId       int     `json:"topic_id"`
	Comment       *string `json:"comment,omitempty"`
}

type NotificationDirectMessage struct {
	ChatId   int     `json:"chat_id"`
	Username string  `json:"username"`
	Avatar   *string `json:"avatar"`
}

type NotificationReaction struct {
	PostId     int    `json:"post_id"`
	TopicId    int64  `json:"topic_id"`
	TopicName  string `json:"topic_name"`
	ReactionId int    `json:"reaction_id"`
	Url        string `json:"url"`
	UserId     int    `json:"user_id"`
	UserName   string `json:"user_name"`
}

type ReactionNotification struct {
	NotificationBase
	Data NotificationReaction `json:"data"`
}

type UserNotificationSetting struct {
	NotificationType string `json:"notification_type"`
	DisableToast     bool   `json:"disable_toast"`
	DisableSound     bool   `json:"disable_sound"`
	DisableAll       bool   `json:"disable_all"`
	DisablePush      bool   `json:"disable_push"`
}

type NotificationPageChanged struct {
	PageType    string  `json:"page_type"`
	Id          *string `json:"id,omitempty"`
	SubforumID  *int    `json:"subforum_id,omitempty"`
	NoHighlight bool    `json:"no_highlight,omitempty"`
}

type NotificationEpisodeStatusChange struct {
	EpisodeId     int    `json:"episode_id"`
	EpisodeName   string `json:"episode_name"`
	NewStatus     int    `json:"new_status"`
	InitiatorId   int    `json:"initiator_id"`
	InitiatorName string `json:"initiator_name"`
}

type EpisodeStatusChangeNotification struct {
	NotificationBase
	Data NotificationEpisodeStatusChange `json:"data"`
}

type NotificationTopicSubscription struct {
	TopicId   int    `json:"topic_id"`
	TopicName string `json:"topic_name"`
	PostId    int    `json:"post_id"`
}

type TopicSubscriptionNotification struct {
	NotificationBase
	Data NotificationTopicSubscription `json:"data"`
}

type NotificationAbsenceStarted struct {
	UserId         int      `json:"user_id"`
	Username       string   `json:"username"`
	AbsenceEndDate string   `json:"absence_end_date"`
	Characters     []string `json:"characters"`
}

type AbsenceStartedNotification struct {
	NotificationBase
	Data NotificationAbsenceStarted `json:"data"`
}

type NotificationAIMessage struct {
	MessageId int `json:"message_id"`
}

type AIMessageNotification struct {
	NotificationBase
	Data NotificationAIMessage `json:"data"`
}

// NotificationPlaylist is the data of playlist_proposal (a playlist proposed for the
// recipient's character, wanted character or episode) and playlist_added (a playlist added to an
// episode the recipient plays in). UserId/UserName is who proposed or added it.
type NotificationPlaylist struct {
	AssociationId int    `json:"association_id"`
	PlaylistId    int    `json:"playlist_id"`
	PlaylistName  string `json:"playlist_name"`
	EntityType    string `json:"entity_type"`
	EntityId      int    `json:"entity_id"`
	EntityName    string `json:"entity_name"`
	TopicId       *int   `json:"topic_id"`
	UserId        int    `json:"user_id"`
	UserName      string `json:"user_name"`
}

type PlaylistNotification struct {
	NotificationBase
	Data NotificationPlaylist `json:"data"`
}

// TypedNotification decodes the stored data JSON into the struct for the
// notification's type. Unknown types and undecodable data return the bare base.
func TypedNotification(base NotificationBase, dataJSON []byte) interface{} {
	var n, data interface{}
	switch base.Type {
	case "mention":
		t := &MentionNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "game":
		t := &GameNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "system":
		t := &SystemNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "auto_archiving":
		t := &AutoArchivingNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "account_update":
		t := &AccountUpdateNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "direct_message":
		t := &DirectMessageNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "reaction":
		t := &ReactionNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "episode_status_change":
		t := &EpisodeStatusChangeNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "topic_subscriptions":
		t := &TopicSubscriptionNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "absence_started":
		t := &AbsenceStartedNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "ai_message":
		t := &AIMessageNotification{NotificationBase: base}
		n, data = t, &t.Data
	case "playlist_proposal", "playlist_added":
		t := &PlaylistNotification{NotificationBase: base}
		n, data = t, &t.Data
	default:
		return base
	}
	if len(dataJSON) == 0 {
		return n
	}
	if err := json.Unmarshal(dataJSON, data); err != nil {
		return base
	}
	return n
}
