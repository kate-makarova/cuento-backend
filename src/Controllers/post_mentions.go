package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Events"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	quoteUserIDRe = regexp.MustCompile(`\[quote[^\]]*\buser-id=(\d+)`)
	mentionRe     = regexp.MustCompile(`@([^\x{200A}]+)\x{200A}`)
)

// notifyMentionedUsers sends a mention notification to every user quoted ([quote ... user-id=X ...])
// or @mentioned (@<username> ) in a new post, once per user and never to the author.
// characterProfileID is the profile the post is written as, nil when it is written as the user.
func notifyMentionedUsers(db *sql.DB, authorID int, characterProfileID *int, postID, topicID int, content string) {
	recipients := mentionedUserIDs(db, content, authorID)
	if len(recipients) == 0 {
		return
	}

	var topicName, authorName string
	if err := db.QueryRow("SELECT name FROM topics WHERE id = ?", topicID).Scan(&topicName); err != nil {
		Services.LogDBError(db, "querying topics", err)
	}
	if err := db.QueryRow("SELECT username FROM users WHERE id = ?", authorID).Scan(&authorName); err != nil {
		Services.LogDBError(db, "querying users", err)
	}
	var characterID *int
	var characterName *string
	if characterProfileID != nil {
		var id int
		var name string
		if err := db.QueryRow(
			"SELECT character_id, cb.name FROM character_profile_base cpb JOIN character_base cb ON cpb.character_id = cb.id WHERE cpb.id = ?",
			*characterProfileID,
		).Scan(&id, &name); err == nil {
			characterID, characterName = &id, &name
		}
	}

	for _, recipientID := range recipients {
		Events.Publish(db, Events.NotificationCreated, Events.NotificationEvent{
			UserID:  recipientID,
			Type:    "mention",
			Message: fmt.Sprintf("%s mentioned you in %s", authorName, topicName),
			Data: Entities.NotificationMention{
				UserId:        authorID,
				UserName:      authorName,
				CharacterId:   characterID,
				CharacterName: characterName,
				PostId:        postID,
				TopicId:       topicID,
				TopicName:     topicName,
			},
		})
	}
}

// mentionedUserIDs returns the users quoted or @mentioned in content, each once, without the author.
// Quoted users come first, in order of appearance.
func mentionedUserIDs(db *sql.DB, content string, authorID int) []int {
	seen := map[int]bool{authorID: true}
	var ids []int
	add := func(id int) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	for _, match := range quoteUserIDRe.FindAllStringSubmatch(content, -1) {
		if id, err := strconv.Atoi(match[1]); err == nil {
			add(id)
		}
	}

	var usernames []interface{}
	seenNames := map[string]bool{}
	for _, match := range mentionRe.FindAllStringSubmatch(content, -1) {
		if !seenNames[match[1]] {
			seenNames[match[1]] = true
			usernames = append(usernames, match[1])
		}
	}
	if len(usernames) == 0 {
		return ids
	}
	rows, err := db.Query("SELECT id FROM users WHERE username IN (?"+strings.Repeat(",?", len(usernames)-1)+")", usernames...)
	if err != nil {
		Logging.Errorf(Services.InstanceOf(db), "Error resolving mentioned usernames: %v", err)
		return ids
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			add(id)
		}
	}
	return ids
}
