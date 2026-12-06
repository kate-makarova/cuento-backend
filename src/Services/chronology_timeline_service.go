package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// chronologyEventRow is one event row of the timeline query, before display values are chosen.
type chronologyEventRow struct {
	id                 int64
	episodeID          sql.NullInt64
	topicID            sql.NullInt64
	title              sql.NullString
	episodeName        sql.NullString
	date               sql.NullString
	description        sql.NullString
	episodeDate        sql.NullString
	episodeDescription sql.NullString
}

// GetChronologyEvents returns one page of a chronology's events ordered by date (descending
// unless ascending), with undated events last, and whether there are more. Events linked to
// episodes the viewer cannot read, or to deleted episodes, are left out.
func GetChronologyEvents(ch Entities.Chronology, viewerID int, ascending bool, page int, db *sql.DB) ([]Entities.ChronologyEvent, bool, error) {
	if page < 1 {
		page = 1
	}
	mapping, err := chronologyEpisodeMapping(ch, db)
	if err != nil {
		return nil, false, err
	}
	visible, err := GetVisibleSubforums(viewerID, "subforum_read", db)
	if err != nil {
		return nil, false, fmt.Errorf("loading visible subforums: %w", err)
	}

	rows, err := queryChronologyEvents(ch, mapping, visible, ascending, page, db)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > chronologyEventPageSize
	if hasMore {
		rows = rows[:chronologyEventPageSize]
	}

	events := make([]Entities.ChronologyEvent, len(rows))
	for i, r := range rows {
		events[i] = buildChronologyEvent(r, mapping, ch.FreeFormatDateId)
	}
	if err := attachChronologyEventCharacters(events, db); err != nil {
		return nil, false, err
	}
	return events, hasMore, nil
}

func queryChronologyEvents(ch Entities.Chronology, mapping episodeFieldMapping, visibleSubforums []int, ascending bool, page int, db *sql.DB) ([]chronologyEventRow, error) {
	var args []interface{}
	episodeSort := "NULL"
	if mapping.DateField != "" {
		episodeSort = episodeSortExpr(mapping.DateField)
		args = append(args, ch.FreeFormatDateId)
	}
	args = append(args, ch.Id)

	visibility := "ce.episode_id IS NULL"
	if len(visibleSubforums) > 0 {
		visibility = fmt.Sprintf("(ce.episode_id IS NULL OR (t.status <> ? AND t.subforum_id IN (%s)))", inPlaceholders(len(visibleSubforums)))
		args = append(args, Entities.DeletedTopic)
		for _, id := range visibleSubforums {
			args = append(args, id)
		}
	}

	direction := "DESC"
	if ascending {
		direction = "ASC"
	}
	query := fmt.Sprintf(`SELECT id, episode_id, topic_id, title, episode_name, date, description, episode_date, episode_description FROM (
			SELECT ce.id, ce.episode_id, eb.topic_id, ce.title, eb.name AS episode_name, ce.date, ce.description,
			       %s AS episode_date, %s AS episode_description,
			       COALESCE(%s, ce.date_sort) AS sort_key
			FROM chronology_events ce
			LEFT JOIN episode_base eb ON eb.id = ce.episode_id
			LEFT JOIN topics t ON t.id = eb.topic_id
			LEFT JOIN episode_flattened ef ON ef.entity_id = eb.id
			WHERE ce.chronology_id = ? AND %s
		) x
		ORDER BY x.sort_key IS NULL, x.sort_key %s, x.id %s
		LIMIT ? OFFSET ?`,
		episodeColumn(mapping.DateField), episodeColumn(mapping.DescriptionField), episodeSort, visibility, direction, direction)
	args = append(args, chronologyEventPageSize+1, (page-1)*chronologyEventPageSize)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing events of chronology %d: %w", ch.Id, err)
	}
	defer rows.Close()

	var out []chronologyEventRow
	for rows.Next() {
		var r chronologyEventRow
		if err := rows.Scan(&r.id, &r.episodeID, &r.topicID, &r.title, &r.episodeName, &r.date, &r.description, &r.episodeDate, &r.episodeDescription); err != nil {
			return nil, fmt.Errorf("scanning event: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing events of chronology %d: %w", ch.Id, err)
	}
	return out, nil
}

// buildChronologyEvent picks the displayed values: the episode's where the event is linked and
// the episode provides them, the event's own otherwise.
func buildChronologyEvent(r chronologyEventRow, mapping episodeFieldMapping, calendarID int) Entities.ChronologyEvent {
	ev := Entities.ChronologyEvent{Id: r.id, Title: r.title.String, Characters: []Entities.ShortCharacter{}}
	linked := r.episodeID.Valid
	if linked {
		episodeID, topicID := r.episodeID.Int64, r.topicID.Int64
		ev.EpisodeId, ev.TopicId = &episodeID, &topicID
		ev.Title = r.episodeName.String
	}

	if r.date.Valid {
		if err := json.Unmarshal([]byte(r.date.String), &ev.ManualDate); err == nil {
			ev.DateText, _ = FreeFormatDateText(ev.ManualDate)
		}
	}
	if text, ok := episodeDateText(r.episodeDate, calendarID); linked && ok {
		ev.DateText, ev.DateFromEpisode = text, true
	}

	if r.description.Valid {
		ev.ManualDescription = &r.description.String
		ev.DescriptionHtml = ParseBBCode(r.description.String)
	}
	if text := strings.TrimSpace(r.episodeDescription.String); linked && text != "" {
		ev.DescriptionFromEpisode = true
		if mapping.DescriptionIsBBCode {
			ev.DescriptionHtml = ParseBBCode(text)
		} else {
			ev.DescriptionHtml = html.EscapeString(text)
		}
	}
	return ev
}

// attachChronologyEventCharacters fills in the characters of a page of events with two batched
// queries: the event's own characters for manual events, the episode's for linked ones.
func attachChronologyEventCharacters(events []Entities.ChronologyEvent, db *sql.DB) error {
	var eventIDs, episodeIDs []int64
	for _, ev := range events {
		if ev.EpisodeId != nil {
			episodeIDs = append(episodeIDs, *ev.EpisodeId)
		} else {
			eventIDs = append(eventIDs, ev.Id)
		}
	}
	byEvent, err := queryCharactersByKey(`SELECT cec.event_id, cb.id, COALESCE(cb.name, ''), cb.avatar
		FROM chronology_event_characters cec JOIN character_base cb ON cb.id = cec.character_id
		WHERE cec.event_id IN (%s) ORDER BY cb.name`, eventIDs, db)
	if err != nil {
		return fmt.Errorf("loading event characters: %w", err)
	}
	byEpisode, err := queryCharactersByKey(`SELECT ec.episode_id, cb.id, COALESCE(cb.name, ''), cb.avatar
		FROM episode_character ec JOIN character_base cb ON cb.id = ec.character_id
		WHERE ec.episode_id IN (%s) ORDER BY cb.name`, episodeIDs, db)
	if err != nil {
		return fmt.Errorf("loading episode characters: %w", err)
	}
	for i := range events {
		chars := byEvent[events[i].Id]
		if events[i].EpisodeId != nil {
			chars = byEpisode[*events[i].EpisodeId]
		}
		if chars != nil {
			events[i].Characters = chars
		}
	}
	return nil
}

// queryCharactersByKey runs a query whose %s takes the IN list for keys and whose rows are
// (key, character id, name, avatar), grouping the characters by key.
func queryCharactersByKey(query string, keys []int64, db *sql.DB) (map[int64][]Entities.ShortCharacter, error) {
	out := map[int64][]Entities.ShortCharacter{}
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]interface{}, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := db.Query(fmt.Sprintf(query, inPlaceholders(len(keys))), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key int64
		var c Entities.ShortCharacter
		if err := rows.Scan(&key, &c.Id, &c.Name, &c.Avatar); err != nil {
			return nil, err
		}
		out[key] = append(out[key], c)
	}
	return out, rows.Err()
}
