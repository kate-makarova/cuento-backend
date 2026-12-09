package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const chronologyEventPageSize = 20

var (
	ErrChronologyEventNotFound  = errors.New("chronology event not found")
	ErrEventTitleLength         = errors.New("event title must be 1 to 255 characters")
	ErrEventDateRequired        = errors.New("event date is required")
	ErrEventDescriptionRequired = errors.New("event description is required")
	ErrEventEpisodeNotFound     = errors.New("episode not found")
	ErrEventEpisodeForbidden    = errors.New("no access to the episode")
	ErrEventEpisodeLinked       = errors.New("the episode is already in this chronology")
	ErrEventCharacterNotFound   = errors.New("character not found")
	ErrEventGroupEpisode        = errors.New("an event group cannot be linked to an episode")
)

// ChronologyEventInput is an event as it is created or updated. Date is the payload of the
// free-format date input ({format_string, placeholders, ...}); nil means no date.
// OverrideDescription makes a linked event show its own description instead of the episode's.
// ParentEventGroup places the event inside an event group; nil puts it at the top level.
type ChronologyEventInput struct {
	EpisodeId           *int64
	Title               string
	Date                map[string]interface{}
	Description         string
	CharacterIds        []int
	OverrideDescription bool
	IsEventGroup        bool
	ParentEventGroup    *int64
}

// EpisodeEventValues says which event values a linked episode provides itself.
type EpisodeEventValues struct {
	Date        bool `json:"date"`
	Description bool `json:"description"`
}

// ValidateChronologyEventInput checks that an event has everything it needs. A manual event
// needs a title, a date and a description. An event linked to an episode needs a date and a
// description only where the episode does not provide them, and a description whenever it
// overrides the episode's. An event group is manual and needs a title and a (start) date; its
// description is optional.
func ValidateChronologyEventInput(in ChronologyEventInput, fromEpisode EpisodeEventValues) error {
	if in.IsEventGroup && in.EpisodeId != nil {
		return ErrEventGroupEpisode
	}
	if in.EpisodeId == nil {
		if n := utf8.RuneCountInString(strings.TrimSpace(in.Title)); n == 0 || n > 255 {
			return ErrEventTitleLength
		}
	}
	if !fromEpisode.Date && !hasFreeFormatDateValue(in.Date) {
		return ErrEventDateRequired
	}
	needsDescription := !in.IsEventGroup && (!fromEpisode.Description || in.OverrideDescription)
	if needsDescription && strings.TrimSpace(in.Description) == "" {
		return ErrEventDescriptionRequired
	}
	return nil
}

func hasFreeFormatDateValue(date map[string]interface{}) bool {
	placeholders, _ := date["placeholders"].(map[string]interface{})
	for _, v := range placeholders {
		if v != nil && v != "" {
			return true
		}
	}
	return false
}

// episodeDateText returns the display text of an episode's date field value when it is filled
// in and uses the chronology's calendar. The SQL in episodeSortExpr mirrors this rule.
func episodeDateText(raw sql.NullString, calendarID int) (string, bool) {
	if !raw.Valid {
		return "", false
	}
	var v struct {
		FreeFormatDateId *int   `json:"free_format_date_id"`
		FormattedString  string `json:"formatted_string"`
	}
	if err := json.Unmarshal([]byte(raw.String), &v); err != nil {
		return "", false
	}
	if v.FreeFormatDateId == nil || *v.FreeFormatDateId != calendarID || v.FormattedString == "" {
		return "", false
	}
	return v.FormattedString, true
}

// episodeSortExpr is the episode date's sort value where episodeDateText would use the date, or
// NULL. It takes the calendar id as its one argument.
func episodeSortExpr(dateField string) string {
	return fmt.Sprintf("CASE WHEN JSON_VALUE(ef.`%[1]s`, '$.free_format_date_id') = ? AND JSON_VALUE(ef.`%[1]s`, '$.formatted_string') <> '' THEN ef.`%[1]s_sort` END", dateField)
}

func episodeColumn(field string) string {
	if field == "" {
		return "NULL"
	}
	return "ef.`" + field + "`"
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func chronologyEpisodeMapping(ch Entities.Chronology, db *sql.DB) (episodeFieldMapping, error) {
	template, err := GetFieldConfig("episode", db)
	if err != nil {
		return episodeFieldMapping{}, fmt.Errorf("loading episode template: %w", err)
	}
	return resolveEpisodeFieldMapping(derefString(ch.EpisodeDateField), derefString(ch.EpisodeDescriptionField), template), nil
}

// GetEpisodeEventValues checks that userID can read the episode and reports which event
// values it provides for the chronology.
func GetEpisodeEventValues(ch Entities.Chronology, episodeID int64, userID int, db *sql.DB) (EpisodeEventValues, error) {
	mapping, err := chronologyEpisodeMapping(ch, db)
	if err != nil {
		return EpisodeEventValues{}, err
	}
	var subforumID int
	var status Entities.TopicStatus
	var date, description sql.NullString
	query := fmt.Sprintf(`SELECT t.subforum_id, t.status, %s, %s
		FROM episode_base eb
		JOIN topics t ON t.id = eb.topic_id
		LEFT JOIN episode_flattened ef ON ef.entity_id = eb.id
		WHERE eb.id = ?`, episodeColumn(mapping.DateField), episodeColumn(mapping.DescriptionField))
	err = db.QueryRow(query, episodeID).Scan(&subforumID, &status, &date, &description)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && status == Entities.DeletedTopic) {
		return EpisodeEventValues{}, ErrEventEpisodeNotFound
	}
	if err != nil {
		return EpisodeEventValues{}, fmt.Errorf("loading episode %d: %w", episodeID, err)
	}
	canRead, err := HasPermission(userID, fmt.Sprintf("subforum_read:%d", subforumID), db)
	if err != nil {
		return EpisodeEventValues{}, fmt.Errorf("checking read access to subforum %d: %w", subforumID, err)
	}
	if !canRead {
		return EpisodeEventValues{}, ErrEventEpisodeForbidden
	}
	_, hasDate := episodeDateText(date, ch.FreeFormatDateId)
	return EpisodeEventValues{
		Date:        hasDate,
		Description: description.Valid && strings.TrimSpace(description.String) != "",
	}, nil
}

// prepareChronologyEvent validates an event and normalizes it: a linked event keeps no title or
// characters of its own (they come from the episode), only a linked event can override a
// description, and character ids are de-duplicated.
func prepareChronologyEvent(ch Entities.Chronology, in *ChronologyEventInput, eventID int64, userID int, db *sql.DB) error {
	in.Title = strings.TrimSpace(in.Title)
	in.Description = strings.TrimSpace(in.Description)
	if in.EpisodeId == nil {
		in.OverrideDescription = false
	}

	var fromEpisode EpisodeEventValues
	if in.EpisodeId != nil {
		var err error
		if fromEpisode, err = GetEpisodeEventValues(ch, *in.EpisodeId, userID, db); err != nil {
			return err
		}
		var linked int
		if err := db.QueryRow("SELECT COUNT(*) FROM chronology_events WHERE chronology_id = ? AND episode_id = ? AND id <> ?",
			ch.Id, *in.EpisodeId, eventID).Scan(&linked); err != nil {
			return fmt.Errorf("checking episode %d in chronology %d: %w", *in.EpisodeId, ch.Id, err)
		}
		if linked > 0 {
			return ErrEventEpisodeLinked
		}
	}
	if err := ValidateChronologyEventInput(*in, fromEpisode); err != nil {
		return err
	}
	if in.EpisodeId != nil {
		in.Title = ""
		in.CharacterIds = nil
	}
	in.CharacterIds = uniqueInts(in.CharacterIds)
	return checkCharactersExist(in.CharacterIds, db)
}

func uniqueInts(ids []int) []int {
	seen := make(map[int]bool, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func inPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func checkCharactersExist(ids []int, db *sql.DB) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM character_base WHERE id IN ("+inPlaceholders(len(ids))+")", args...).Scan(&n); err != nil {
		return fmt.Errorf("checking characters: %w", err)
	}
	if n != len(ids) {
		return ErrEventCharacterNotFound
	}
	return nil
}

// writeChronologyEventDetails stores the event's date (in the chronology's calendar) and its
// characters. It expects the event's character rows to be absent.
func writeChronologyEventDetails(tx *sql.Tx, ch Entities.Chronology, eventID int64, in ChronologyEventInput) error {
	var dateJSON interface{}
	var dateSort interface{}
	if hasFreeFormatDateValue(in.Date) {
		date := make(map[string]interface{}, len(in.Date))
		for k, v := range in.Date {
			date[k] = v
		}
		date["free_format_date_id"] = float64(ch.FreeFormatDateId) // the stored-value builder reads JSON numbers
		delete(date, "is_custom")
		stored, sortVal, err := buildFreeFormatDateStoredValue(date, eventID, "chronology_event", tx)
		if err != nil {
			return fmt.Errorf("encoding date of event %d: %w", eventID, err)
		}
		dateJSON, dateSort = stored, sortVal
	}
	if _, err := tx.Exec("UPDATE chronology_events SET date = ?, date_sort = ? WHERE id = ?", dateJSON, dateSort, eventID); err != nil {
		return fmt.Errorf("saving date of event %d: %w", eventID, err)
	}
	if len(in.CharacterIds) == 0 {
		return nil
	}
	values := make([]string, len(in.CharacterIds))
	args := make([]interface{}, 0, 2*len(in.CharacterIds))
	for i, id := range in.CharacterIds {
		values[i] = "(?, ?)"
		args = append(args, eventID, id)
	}
	if _, err := tx.Exec("INSERT INTO chronology_event_characters (event_id, character_id) VALUES "+strings.Join(values, ", "), args...); err != nil {
		return fmt.Errorf("saving characters of event %d: %w", eventID, err)
	}
	return nil
}

// CreateChronologyEvent validates and stores a new event and returns its id.
func CreateChronologyEvent(ch Entities.Chronology, in ChronologyEventInput, userID int, db *sql.DB) (int64, error) {
	if err := prepareChronologyEvent(ch, &in, 0, userID, db); err != nil {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	level, err := placeChronologyEvent(tx, ch.Id, 0, in)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO chronology_events
		(chronology_id, episode_id, title, description, override_description, is_event_group, parent_event_group, level, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ch.Id, in.EpisodeId, nullIfEmpty(in.Title), nullIfEmpty(in.Description), in.OverrideDescription, in.IsEventGroup, in.ParentEventGroup, level, userID)
	if err != nil {
		return 0, fmt.Errorf("inserting event: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading event id: %w", err)
	}
	if err := writeChronologyEventDetails(tx, ch, id, in); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing event: %w", err)
	}
	return id, nil
}

// UpdateChronologyEvent validates and replaces an event of the chronology.
func UpdateChronologyEvent(ch Entities.Chronology, eventID int64, in ChronologyEventInput, userID int, db *sql.DB) error {
	if err := prepareChronologyEvent(ch, &in, eventID, userID, db); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	level, err := placeChronologyEvent(tx, ch.Id, eventID, in)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE chronology_events SET episode_id = ?, title = ?, description = ?, override_description = ?,
			is_event_group = ?, parent_event_group = ?, level = ?
		WHERE id = ? AND chronology_id = ?`,
		in.EpisodeId, nullIfEmpty(in.Title), nullIfEmpty(in.Description), in.OverrideDescription,
		in.IsEventGroup, in.ParentEventGroup, level, eventID, ch.Id); err != nil {
		return fmt.Errorf("updating event %d: %w", eventID, err)
	}
	if err := relevelChronologyEventDescendants(tx, eventID, level); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM chronology_event_characters WHERE event_id = ?", eventID); err != nil {
		return fmt.Errorf("clearing characters of event %d: %w", eventID, err)
	}
	if err := writeChronologyEventDetails(tx, ch, eventID, in); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing event %d: %w", eventID, err)
	}
	return nil
}

// DeleteChronologyEvent removes an event and, for an event group, every event nested in it;
// their character rows go with them (cascade).
func DeleteChronologyEvent(eventID int64, db *sql.DB) error {
	descendants, err := chronologyEventDescendants(db, eventID)
	if err != nil {
		return err
	}
	args := []interface{}{eventID}
	for _, d := range descendants {
		args = append(args, d.id)
	}
	if _, err := db.Exec("DELETE FROM chronology_events WHERE id IN ("+inPlaceholders(len(args))+")", args...); err != nil {
		return fmt.Errorf("deleting event %d: %w", eventID, err)
	}
	return nil
}

// GetEventChronologyId returns the id of the chronology an event belongs to.
func GetEventChronologyId(eventID int64, db *sql.DB) (int, error) {
	var chronologyID int
	err := db.QueryRow("SELECT chronology_id FROM chronology_events WHERE id = ?", eventID).Scan(&chronologyID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrChronologyEventNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("loading event %d: %w", eventID, err)
	}
	return chronologyID, nil
}
