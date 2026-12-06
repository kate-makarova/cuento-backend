package EventHandlers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// isVectorEnabled checks whether the given subforum+bucket pair is configured
// for vector indexing in vector_search_bucket_subforum.
func isVectorEnabled(subforumID int, bucket string, db *sql.DB) bool {
	var count int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM vector_search_bucket_subforum WHERE subforum_id = ? AND bucket = ?`,
		subforumID, bucket,
	).Scan(&count); err != nil {
		Services.LogDBError(db, "querying vector_search_bucket_subforum", err)
	}
	return count > 0
}

// postBucket returns the Qdrant bucket for a given topic type, or ("", false) if not applicable.
func postBucket(topicType Entities.TopicType) (string, bool) {
	switch topicType {
	case Entities.EpisodeTopic:
		return Services.SonicBucketGamePosts, true
	case Entities.GeneralTopic:
		return Services.SonicBucketGeneralPosts, true
	case Entities.LoreTopic:
		return Services.SonicBucketLorePosts, true
	}
	return "", false
}

func updateQdrantCursor(bucket string, id int64, db *sql.DB) {
	if _, err := db.Exec(
		`INSERT INTO qdrant_ingest_cursor (bucket, last_id, date_ingested) VALUES (?, ?, NOW())
		 ON DUPLICATE KEY UPDATE last_id = GREATEST(last_id, VALUES(last_id)), date_ingested = VALUES(date_ingested)`,
		bucket, id,
	); err != nil {
		Services.LogDBError(db, "inserting into qdrant_ingest_cursor", err)
	}
}

func RegisterQdrantEventHandlers() {
	// ── Posts ────────────────────────────────────────────────────────────────

	Events.Subscribe(Events.PostCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.PostCreatedEvent)
		if !ok {
			return
		}
		if !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}

		var topicType Entities.TopicType
		if err := db.QueryRow("SELECT type FROM topics WHERE id = ?", event.TopicID).Scan(&topicType); err != nil {
			return
		}
		bucket, ok := postBucket(topicType)
		if !ok {
			return
		}

		switch event.Type {
		case "", "post_created":
			if !isVectorEnabled(event.SubforumID, bucket, db) {
				return
			}
			if err := Services.EnqueueEmbedding(bucket, int64(event.Post.Id), db); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error enqueueing post %d for embedding: %v", event.Post.Id, err)
			} else {
				updateQdrantCursor(bucket, int64(event.Post.Id), db)
			}

		case "post_updated":
			if !isVectorEnabled(event.SubforumID, bucket, db) {
				return
			}
			if err := Services.EnqueueEmbedding(bucket, int64(event.Post.Id), db); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error enqueueing post %d for re-embedding: %v", event.Post.Id, err)
			}

		case "post_deleted":
			if err := Services.QdrantDelete(Services.SiteFor(db), bucket, strconv.Itoa(event.Post.Id)); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error deleting post %d from Qdrant: %v", event.Post.Id, err)
			}
		}
	})

	// ── Characters ───────────────────────────────────────────────────────────

	Events.Subscribe(Events.CharacterAccepted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterAcceptedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketCharacters, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketCharacters, int64(event.CharacterID), db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing character %d for embedding: %v", event.CharacterID, err)
		} else {
			updateQdrantCursor(Services.SonicBucketCharacters, int64(event.CharacterID), db)
		}
	})

	Events.Subscribe(Events.CharacterDeactivated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterDeactivatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if err := Services.QdrantDelete(Services.SiteFor(db), Services.SonicBucketCharacters, strconv.Itoa(event.CharacterID)); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error removing character %d from Qdrant: %v", event.CharacterID, err)
		}
	})

	Events.Subscribe(Events.CharacterUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.CharacterUpdatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketCharacters, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketCharacters, event.CharacterID, db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing character %d for re-embedding: %v", event.CharacterID, err)
		}
	})

	// ── Episodes ─────────────────────────────────────────────────────────────

	Events.Subscribe(Events.EpisodeCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeCreatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketEpisodes, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketEpisodes, event.EpisodeID, db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing episode %d for embedding: %v", event.EpisodeID, err)
		} else {
			updateQdrantCursor(Services.SonicBucketEpisodes, event.EpisodeID, db)
		}
	})

	Events.Subscribe(Events.EpisodeUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeUpdatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketEpisodes, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketEpisodes, event.EpisodeID, db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing episode %d for re-embedding: %v", event.EpisodeID, err)
		}
	})

	// ── Wanted Characters ────────────────────────────────────────────────────

	Events.Subscribe(Events.WantedCharacterCreated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.WantedCharacterCreatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketWantedPosts, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketWantedPosts, event.WantedCharacterID, db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing wanted character %d for embedding: %v", event.WantedCharacterID, err)
		} else {
			updateQdrantCursor(Services.SonicBucketWantedPosts, event.WantedCharacterID, db)
		}
	})

	Events.Subscribe(Events.WantedCharacterUpdated, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.WantedCharacterUpdatedEvent)
		if !ok || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		if !isVectorEnabled(event.SubforumID, Services.SonicBucketWantedPosts, db) {
			return
		}
		if err := Services.EnqueueEmbedding(Services.SonicBucketWantedPosts, event.WantedCharacterID, db); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error enqueueing wanted character %d for re-embedding: %v", event.WantedCharacterID, err)
		}
	})

	// ── Bulk deletes ─────────────────────────────────────────────────────────

	// When topics are deleted, remove all associated posts and entity vectors.
	Events.Subscribe(Events.TopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.TopicsDeletedEvent)
		if !ok || len(event.TopicIDs) == 0 || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}

		placeholders := strings.Repeat("?,", len(event.TopicIDs)-1) + "?"
		args := make([]interface{}, len(event.TopicIDs))
		for i, id := range event.TopicIDs {
			args[i] = id
		}

		postIDs := map[string][]string{
			Services.SonicBucketGamePosts:    {},
			Services.SonicBucketGeneralPosts: {},
			Services.SonicBucketLorePosts:    {},
		}
		postRows, err := db.Query(
			fmt.Sprintf("SELECT p.id, t.type FROM posts p JOIN topics t ON p.topic_id = t.id WHERE t.id IN (%s)", placeholders),
			args...,
		)
		if err == nil {
			defer postRows.Close()
			for postRows.Next() {
				var postID int64
				var topicType Entities.TopicType
				if postRows.Scan(&postID, &topicType) != nil {
					continue
				}
				if b, ok := postBucket(topicType); ok {
					postIDs[b] = append(postIDs[b], strconv.FormatInt(postID, 10))
				}
			}
		}
		for bucket, ids := range postIDs {
			if err := Services.QdrantDeleteBatch(Services.SiteFor(db), bucket, ids); err != nil {
				Logging.Errorf(Services.InstanceOf(db), "Error deleting posts from Qdrant bucket %s on topic delete: %v", bucket, err)
			}
		}

		charRows, err := db.Query(
			fmt.Sprintf("SELECT id FROM character_base WHERE topic_id IN (%s)", placeholders), args...,
		)
		if err == nil {
			defer charRows.Close()
			for charRows.Next() {
				var id int64
				if charRows.Scan(&id) == nil {
					_ = Services.QdrantDelete(Services.SiteFor(db), Services.SonicBucketCharacters, strconv.FormatInt(id, 10))
				}
			}
		}

		wantedRows, err := db.Query(
			fmt.Sprintf("SELECT id FROM wanted_character_base WHERE topic_id IN (%s)", placeholders), args...,
		)
		if err == nil {
			defer wantedRows.Close()
			for wantedRows.Next() {
				var id int64
				if wantedRows.Scan(&id) == nil {
					_ = Services.QdrantDelete(Services.SiteFor(db), Services.SonicBucketWantedPosts, strconv.FormatInt(id, 10))
				}
			}
		}
	})

	// When episode topics are deleted, remove their vectors.
	Events.Subscribe(Events.EpisodeTopicsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.EpisodeTopicsDeletedEvent)
		if !ok || len(event.EpisodeIDs) == 0 || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		ids := make([]string, len(event.EpisodeIDs))
		for i, id := range event.EpisodeIDs {
			ids[i] = strconv.Itoa(id)
		}
		if err := Services.QdrantDeleteBatch(Services.SiteFor(db), Services.SonicBucketEpisodes, ids); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error deleting episodes from Qdrant: %v", err)
		}
	})

	// When a topic batch of general posts is deleted, remove them from Qdrant.
	Events.Subscribe(Events.GeneralPostsDeleted, func(db *sql.DB, data Events.EventData) {
		event, ok := data.(Events.GeneralPostsDeletedEvent)
		if !ok || len(event.PostIDs) == 0 || !Services.QdrantAvailable(Services.SiteFor(db)) {
			return
		}
		ids := make([]string, len(event.PostIDs))
		for i, id := range event.PostIDs {
			ids[i] = strconv.Itoa(id)
		}
		if err := Services.QdrantDeleteBatch(Services.SiteFor(db), Services.SonicBucketGeneralPosts, ids); err != nil {
			Logging.Errorf(Services.InstanceOf(db), "Error deleting general posts from Qdrant: %v", err)
		}
	})
}
