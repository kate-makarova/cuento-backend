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
	id                  int64
	episodeID           sql.NullInt64
	topicID             sql.NullInt64
	title               sql.NullString
	episodeName         sql.NullString
	date                sql.NullString
	description         sql.NullString
	episodeDate         sql.NullString
	episodeDescription  sql.NullString
	overrideDescription bool
	isEventGroup        bool
	parentEventGroup    sql.NullInt64
	level               int
}

// chronologyEventQuery reads a chronology's events for one viewer in display order: by date
// (descending unless ascending), undated events last.
type chronologyEventQuery struct {
	ch        Entities.Chronology
	mapping   episodeFieldMapping
	visible   []int
	ascending bool
	db        *sql.DB
}

// GetChronologyEvents returns one page of a chronology's top-level events, each with the events
// nested in it, and whether there are more top-level events. Events linked to episodes the
// viewer cannot read, or to deleted episodes, are left out.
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
	q := chronologyEventQuery{ch: ch, mapping: mapping, visible: visible, ascending: ascending, db: db}

	topRows, err := q.run("", nil, "ce.parent_event_group IS NULL", nil,
		"LIMIT ? OFFSET ?", []interface{}{chronologyEventPageSize + 1, (page - 1) * chronologyEventPageSize})
	if err != nil {
		return nil, false, err
	}
	hasMore := len(topRows) > chronologyEventPageSize
	if hasMore {
		topRows = topRows[:chronologyEventPageSize]
	}
	nestedRows, err := q.nestedIn(topRows)
	if err != nil {
		return nil, false, err
	}

	top := q.build(topRows)
	nested := q.build(nestedRows)
	all := make([]Entities.ChronologyEvent, 0, len(top)+len(nested))
	all = append(append(all, top...), nested...)
	if err := attachChronologyEventCharacters(all, db); err != nil {
		return nil, false, err
	}
	return nestChronologyEvents(all[:len(top)], all[len(top):]), hasMore, nil
}

// nestedIn returns the events nested, at any depth, in the groups among rows.
func (q chronologyEventQuery) nestedIn(rows []chronologyEventRow) ([]chronologyEventRow, error) {
	var groupIDs []interface{}
	for _, r := range rows {
		if r.isEventGroup {
			groupIDs = append(groupIDs, r.id)
		}
	}
	if len(groupIDs) == 0 {
		return nil, nil
	}
	cte := `WITH RECURSIVE tree (id) AS (
			SELECT id FROM chronology_events WHERE parent_event_group IN (` + inPlaceholders(len(groupIDs)) + `)
			UNION ALL
			SELECT ce.id FROM chronology_events ce JOIN tree ON ce.parent_event_group = tree.id
		) `
	return q.run(cte, groupIDs, "ce.id IN (SELECT id FROM tree)", nil, "", nil)
}

// run reads the chronology's events matching scope, in display order. prefix goes before the
// SELECT (a CTE the scope can use) and suffix after the ORDER BY; each comes with its arguments.
func (q chronologyEventQuery) run(prefix string, prefixArgs []interface{}, scope string, scopeArgs []interface{}, suffix string, suffixArgs []interface{}) ([]chronologyEventRow, error) {
	args := append([]interface{}{}, prefixArgs...)
	episodeSort := "NULL"
	if q.mapping.DateField != "" {
		episodeSort = episodeSortExpr(q.mapping.DateField)
		args = append(args, q.ch.FreeFormatDateId)
	}
	args = append(args, q.ch.Id)
	args = append(args, scopeArgs...)

	visibility := "ce.episode_id IS NULL"
	if len(q.visible) > 0 {
		visibility = fmt.Sprintf("(ce.episode_id IS NULL OR (t.status <> ? AND t.subforum_id IN (%s)))", inPlaceholders(len(q.visible)))
		args = append(args, Entities.DeletedTopic)
		for _, id := range q.visible {
			args = append(args, id)
		}
	}
	args = append(args, suffixArgs...)

	direction := "DESC"
	if q.ascending {
		direction = "ASC"
	}
	query := fmt.Sprintf(`%sSELECT id, episode_id, topic_id, title, episode_name, date, description, episode_date, episode_description,
			override_description, is_event_group, parent_event_group, level FROM (
			SELECT ce.id, ce.episode_id, eb.topic_id, ce.title, eb.name AS episode_name, ce.date, ce.description,
			       %s AS episode_date, %s AS episode_description,
			       ce.override_description, ce.is_event_group, ce.parent_event_group, ce.level,
			       COALESCE(%s, ce.date_sort) AS sort_key
			FROM chronology_events ce
			LEFT JOIN episode_base eb ON eb.id = ce.episode_id
			LEFT JOIN topics t ON t.id = eb.topic_id
			LEFT JOIN episode_flattened ef ON ef.entity_id = eb.id
			WHERE ce.chronology_id = ? AND %s AND %s
		) x
		ORDER BY x.sort_key IS NULL, x.sort_key %s, x.id %s
		%s`,
		prefix, episodeColumn(q.mapping.DateField), episodeColumn(q.mapping.DescriptionField), episodeSort,
		scope, visibility, direction, direction, suffix)

	rows, err := q.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing events of chronology %d: %w", q.ch.Id, err)
	}
	defer rows.Close()

	var out []chronologyEventRow
	for rows.Next() {
		var r chronologyEventRow
		if err := rows.Scan(&r.id, &r.episodeID, &r.topicID, &r.title, &r.episodeName, &r.date, &r.description,
			&r.episodeDate, &r.episodeDescription, &r.overrideDescription, &r.isEventGroup, &r.parentEventGroup, &r.level); err != nil {
			return nil, fmt.Errorf("scanning event: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing events of chronology %d: %w", q.ch.Id, err)
	}
	return out, nil
}

func (q chronologyEventQuery) build(rows []chronologyEventRow) []Entities.ChronologyEvent {
	events := make([]Entities.ChronologyEvent, len(rows))
	for i, r := range rows {
		events[i] = buildChronologyEvent(r, q.mapping, q.ch.FreeFormatDateId)
	}
	return events
}

// buildChronologyEvent picks the displayed values: the episode's where the event is linked and
// the episode provides them, the event's own otherwise. A description the event overrides is
// always its own.
func buildChronologyEvent(r chronologyEventRow, mapping episodeFieldMapping, calendarID int) Entities.ChronologyEvent {
	ev := Entities.ChronologyEvent{
		Id:                  r.id,
		Title:               r.title.String,
		Characters:          []Entities.ShortCharacter{},
		Children:            []Entities.ChronologyEvent{},
		OverrideDescription: r.overrideDescription,
		IsEventGroup:        r.isEventGroup,
		Level:               r.level,
	}
	if r.parentEventGroup.Valid {
		parent := r.parentEventGroup.Int64
		ev.ParentEventGroup = &parent
	}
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
	overridden := r.overrideDescription && r.description.Valid
	if text := strings.TrimSpace(r.episodeDescription.String); linked && text != "" && !overridden {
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
