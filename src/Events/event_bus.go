package Events

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"sync"
	"time"
)

type EventType string

const (
	TopicCreated                 EventType = "TopicCreated"
	PostCreated                  EventType = "PostCreated"
	NotificationCreated          EventType = "NotificationCreated"
	UserReadingTopic             EventType = "UserReadingTopic"
	CharacterCreated             EventType = "CharacterCreated"
	EpisodeCreated               EventType = "EpisodeCreated"
	CharacterAccepted            EventType = "CharacterAccepted"
	UserRegistered               EventType = "UserRegistered"
	UserActivityChanged          EventType = "UserActivityChanged"
	DirectMessageCreated         EventType = "DirectMessageCreated"
	WantedCharacterCreated       EventType = "WantedCharacterCreated"
	StaticFileUploaded           EventType = "StaticFileUploaded"
	ReactionCreated              EventType = "ReactionCreated"
	ReactionDeleted              EventType = "ReactionDeleted"
	TopicsMoved                  EventType = "TopicsMoved"
	TopicsDeleted                EventType = "TopicsDeleted"
	EpisodeTopicsDeleted         EventType = "EpisodeTopicsDeleted"
	CharacterActivated           EventType = "CharacterActivated"
	CharacterDeactivated         EventType = "CharacterDeactivated"
	CharacterStatusChanged       EventType = "CharacterStatusChanged"
	EpisodeStatusChanged         EventType = "EpisodeStatusChanged"
	WantedCharacterStatusChanged EventType = "WantedCharacterStatusChanged"
	UserWiped                    EventType = "UserWiped"
	UserStatusChanged            EventType = "UserStatusChanged"
	CharacterUpdated             EventType = "CharacterUpdated"
	PostProfileChanged           EventType = "PostProfileChanged"
	EpisodeUpdated               EventType = "EpisodeUpdated"
	WantedCharacterUpdated       EventType = "WantedCharacterUpdated"
	SubforumUpdated              EventType = "SubforumUpdated"
	PostCountUpdated             EventType = "PostCountUpdated"
	TopicFull                    EventType = "TopicFull"
	TopicStatusChanged           EventType = "TopicStatusChanged"
	PostsMoved                   EventType = "PostsMoved"
	GeneralPostsDeleted          EventType = "GeneralPostsDeleted"
	UserAbsenceStarted           EventType = "UserAbsenceStarted"
	ArcCreated                   EventType = "ArcCreated"
	ArcGMsUpdated                EventType = "ArcGMsUpdated"
	NpcUsed                      EventType = "NpcUsed"
)

type EventData interface{}

// TopicCreatedEvent counts the topic only: its opening post is announced separately as PostCreated.
type TopicCreatedEvent struct {
	Type       string `json:"type"`
	TopicID    int64
	SubforumID int
}

type PostCreatedEvent struct {
	Type       string        `json:"type"`
	TopicID    int64         `json:"topic_id"`
	SubforumID int           `json:"subforum_id"`
	Post       Entities.Post `json:"post"`
}

type PostCountUpdatedEvent struct {
	UserID    int
	TopicID   int64
	PostCount int
	IsGame    bool // true = episode post, false = general post
	Post      Entities.Post
	SubforumID int
}

type NotificationEvent struct {
	UserID  int         `json:"user_id"`
	Type    string      `json:"type"` // e.g., "info", "success", "error"
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

type UserReadingTopicEvent struct {
	TopicID string `json:"topic_id"`
}

type CharacterCreatedEvent struct {
	CharacterID  int64
	SubforumID   int
	TopicID      int64
	TopicName    string
	AuthorUserID int
}

type EpisodeCreatedEvent struct {
	EpisodeID  int64
	SubforumID int
	TopicID    int64
	TopicName  string
	UserID     int
}

type CharacterAcceptedEvent struct {
	CharacterID   int
	CharacterName string
	UserID        int
	TopicID       int
	SubforumID    int
}

type UserRegisteredEvent struct {
	UserID   int
	Username string
}

type UserActivityChangedEvent struct {
	UserID int
}

type WantedCharacterCreatedEvent struct {
	WantedCharacterID int64
	SubforumID        int
	TopicID           int64
	TopicName         string
	AuthorUserID      int
}

type DirectMessageCreatedEvent struct {
	MessageID   int64
	ChatID      int
	SenderID    int
	Ciphertext  string
	IV          string
	KeyAuthor   string
	KeyReceiver string
	DateSend    time.Time
}

type StaticFileUploadedEvent struct {
	FileType string
}

type CharacterActivatedEvent struct {
	CharacterID int
}

type CharacterDeactivatedEvent struct {
	CharacterID int
}

type CharacterStatusChangedEvent struct {
	CharacterID int
	UserID      int
	OldStatus   Entities.CharacterStatus
	NewStatus   Entities.CharacterStatus
}

type EpisodeStatusChangedEvent struct {
	EpisodeID  int
	TopicID    int64
	SubforumID int
	OldStatus  Entities.EpisodeStatus
	NewStatus  Entities.EpisodeStatus
}

type WantedCharacterStatusChangedEvent struct {
	WantedCharacterID int
	TopicID           int64
	SubforumID        int
	OldStatus         Entities.WantedCharacterStatus
	NewStatus         Entities.WantedCharacterStatus
}

type TopicsMovedEvent struct {
	SubforumIDs []int // all affected subforum IDs (sources + target)
}

type TopicsDeletedEvent struct {
	TopicIDs    []int // topics deleted by this call (topics that were already deleted are left out)
	SubforumIDs []int // subforums that had topics deleted
	// What the forum totals lose, counted before the delete: the topics' non-deleted posts
	// (EpisodePostCount of them in scenes) and the characters whose sheets they were.
	PostCount            int
	EpisodePostCount     int
	CharacterCount       int
	ActiveCharacterCount int
}

type EpisodeTopicsDeletedEvent struct {
	EpisodeIDs []int // episode IDs whose topics were deleted
}

type UserWipedEvent struct {
	CharacterCount int
	// WasActive: the account was active (not archived or banned) when it was wiped.
	WasActive bool
}

// UserStatusChangedEvent is published only when a user's status really changed
// (archive, ban, reactivate).
type UserStatusChangedEvent struct {
	UserID    int
	OldStatus Entities.UserStatus
	NewStatus Entities.UserStatus
}

type GeneralPostsDeletedEvent struct {
	TopicID    int
	SubforumID int
	Count      int
	PostIDs    []int
}

type CharacterUpdatedEvent struct {
	CharacterID int64
	SubforumID  int
}

type PostProfileChangedEvent struct {
	PostID          int
	TopicID         int64
	PostDateCreated time.Time
	OldCharacterID  *int
	NewCharacterID  *int
}

type EpisodeUpdatedEvent struct {
	EpisodeID        int64
	SubforumID       int
	UserID           int
	PrevMaskUserIDs  []int
	NewMaskUserIDs   []int
	PrevCharacterIDs []int
	NewCharacterIDs  []int
}

type WantedCharacterUpdatedEvent struct {
	WantedCharacterID int64
	SubforumID        int
}

type SubforumUpdatedEvent struct {
	SubforumID int
}

type TopicFullEvent struct {
	TopicID             int64
	SubforumID          int
	TopicName           string
	TriggeredByUser     int       // user ID of the post that filled the topic (0 if unknown)
	TriggeredByPostDate time.Time // creation date of the post that filled the topic
}

type TopicStatusChangedEvent struct {
	TopicID    int64
	SubforumID int
	OldStatus  int
	NewStatus  int
}

type PostsMovedEvent struct {
	PostIDs             []int
	SourceTopicIDs      []int
	TargetTopicID       int
	AffectedSubforumIDs []int
}

type UserAbsenceStartedEvent struct {
	UserID         int
	AbsenceEndDate time.Time
}

type ArcCreatedEvent struct {
	ArcID        int
	Title        string
	GMUserIDs    []int
}

type ArcGMsUpdatedEvent struct {
	ArcID        int
	PrevGMUserIDs []int
	NewGMUserIDs  []int
}

type ReactionCreatedEvent struct {
	TopicID      int64  `json:"topic_id"`
	TopicName    string `json:"topic_name"`
	PostID       int    `json:"post_id"`
	PostAuthorID int    `json:"post_author_id"`
	ReactionID   int    `json:"reaction_id"`
	Url          string `json:"url"`
	UserID       int    `json:"user_id"`
	UserName     string `json:"user_name"`
}

type ReactionDeletedEvent struct {
	TopicID    int64 `json:"topic_id"`
	PostID     int   `json:"post_id"`
	ReactionID int   `json:"reaction_id"`
	UserID     int   `json:"user_id"`
}

type NpcUsedEvent struct {
	PostID   int
	Content  string
	IsUpdate bool
}

type EventHandler func(db *sql.DB, data EventData)

var (
	subscribers = make(map[EventType][]EventHandler)
	mu          sync.RWMutex
)

func Subscribe(eventType EventType, handler EventHandler) {
	mu.Lock()
	defer mu.Unlock()
	subscribers[eventType] = append(subscribers[eventType], handler)
}

func Publish(db *sql.DB, eventType EventType, data EventData) {
	mu.RLock()
	defer mu.RUnlock()
	if handlers, found := subscribers[eventType]; found {
		for _, handler := range handlers {
			// Run handlers in a goroutine to avoid blocking the main request
			go handler(db, data)
		}
	}
}
