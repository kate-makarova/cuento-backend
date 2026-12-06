package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const chronologyListPageSize = 50

var (
	ErrChronologyNotFound         = errors.New("chronology not found")
	ErrChronologyTitleLength      = errors.New("chronology title must be 1 to 255 characters")
	ErrChronologyCalendarNotFound = errors.New("calendar not found")
	ErrChronologyFactionNotFound  = errors.New("faction not found")
	ErrChronologyEpisodeDateField = errors.New("episode date field must be a free-format date field of the episode template")
	ErrChronologyEpisodeDescField = errors.New("episode description field must be a text field of the episode template")
	ErrChronologyCalendarLocked   = errors.New("the calendar cannot change while the chronology has events")
)

// ChronologyInput is a chronology as it is created or updated. Empty episode field names mean
// "not mapped".
type ChronologyInput struct {
	Title                   string
	FactionId               *int
	FreeFormatDateId        int
	EpisodeDateField        string
	EpisodeDescriptionField string
}

// episodeFieldMapping holds the episode fields a chronology maps that are still valid in the
// episode template; an empty name means the field is not mapped.
type episodeFieldMapping struct {
	DateField           string
	DescriptionField    string
	DescriptionIsBBCode bool
}

// resolveEpisodeFieldMapping checks the chronology's mapped episode fields against the episode
// template. A field the template no longer has, or whose type changed, counts as unmapped, so a
// template change never puts an unknown column name into a query.
func resolveEpisodeFieldMapping(dateField, descriptionField string, template []Entities.CustomFieldConfig) episodeFieldMapping {
	var m episodeFieldMapping
	for _, f := range template {
		switch {
		case dateField != "" && f.MachineFieldName == dateField && f.FieldType == "free_format_date":
			m.DateField = dateField
		case descriptionField != "" && f.MachineFieldName == descriptionField && (f.FieldType == "text" || f.FieldType == "string"):
			m.DescriptionField = descriptionField
			m.DescriptionIsBBCode = f.FieldType == "text"
		}
	}
	return m
}

// ValidateChronologyInput checks the title and that the mapped episode fields exist in the
// episode template with a fitting type.
func ValidateChronologyInput(in ChronologyInput, template []Entities.CustomFieldConfig) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(in.Title)); n == 0 || n > 255 {
		return ErrChronologyTitleLength
	}
	m := resolveEpisodeFieldMapping(in.EpisodeDateField, in.EpisodeDescriptionField, template)
	if in.EpisodeDateField != "" && m.DateField == "" {
		return ErrChronologyEpisodeDateField
	}
	if in.EpisodeDescriptionField != "" && m.DescriptionField == "" {
		return ErrChronologyEpisodeDescField
	}
	return nil
}

// CanEditChronology reports whether userID may change a chronology owned by ownerID (and its
// events): edit_own_chronology for the owner, edit_others_chronology for everyone else.
func CanEditChronology(userID, ownerID int, db *sql.DB) (bool, error) {
	if userID == 0 {
		return false, nil
	}
	permission := "edit_others_chronology"
	if userID == ownerID {
		permission = "edit_own_chronology"
	}
	return HasPermission(userID, permission, db)
}

func validateChronologyReferences(in ChronologyInput, db *sql.DB) error {
	template, err := GetFieldConfig("episode", db)
	if err != nil {
		return fmt.Errorf("loading episode template: %w", err)
	}
	if err := ValidateChronologyInput(in, template); err != nil {
		return err
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM free_format_date_settings WHERE id = ?", in.FreeFormatDateId).Scan(&n); err != nil {
		return fmt.Errorf("checking calendar %d: %w", in.FreeFormatDateId, err)
	}
	if n == 0 {
		return ErrChronologyCalendarNotFound
	}
	if in.FactionId == nil {
		return nil
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM factions WHERE id = ?", *in.FactionId).Scan(&n); err != nil {
		return fmt.Errorf("checking faction %d: %w", *in.FactionId, err)
	}
	if n == 0 {
		return ErrChronologyFactionNotFound
	}
	return nil
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// CreateChronology stores a new chronology owned by userID and returns its id.
func CreateChronology(in ChronologyInput, userID int, db *sql.DB) (int, error) {
	if err := validateChronologyReferences(in, db); err != nil {
		return 0, err
	}
	res, err := db.Exec(`INSERT INTO chronologies (title, faction_id, free_format_date_id, episode_date_field, episode_description_field, created_by)
		VALUES (?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(in.Title), in.FactionId, in.FreeFormatDateId, nullIfEmpty(in.EpisodeDateField), nullIfEmpty(in.EpisodeDescriptionField), userID)
	if err != nil {
		return 0, fmt.Errorf("inserting chronology: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading chronology id: %w", err)
	}
	return int(id), nil
}

// UpdateChronology replaces a chronology's settings. The calendar can only change while the
// chronology has no events, since their dates are stored in the old calendar.
func UpdateChronology(current Entities.Chronology, in ChronologyInput, db *sql.DB) error {
	if err := validateChronologyReferences(in, db); err != nil {
		return err
	}
	if in.FreeFormatDateId != current.FreeFormatDateId {
		var events int
		if err := db.QueryRow("SELECT COUNT(*) FROM chronology_events WHERE chronology_id = ?", current.Id).Scan(&events); err != nil {
			return fmt.Errorf("counting events of chronology %d: %w", current.Id, err)
		}
		if events > 0 {
			return ErrChronologyCalendarLocked
		}
	}
	_, err := db.Exec(`UPDATE chronologies SET title = ?, faction_id = ?, free_format_date_id = ?, episode_date_field = ?, episode_description_field = ?
		WHERE id = ?`,
		strings.TrimSpace(in.Title), in.FactionId, in.FreeFormatDateId, nullIfEmpty(in.EpisodeDateField), nullIfEmpty(in.EpisodeDescriptionField), current.Id)
	if err != nil {
		return fmt.Errorf("updating chronology %d: %w", current.Id, err)
	}
	return nil
}

// DeleteChronology removes a chronology; its events and their characters go with it (cascade).
func DeleteChronology(id int, db *sql.DB) error {
	if _, err := db.Exec("DELETE FROM chronologies WHERE id = ?", id); err != nil {
		return fmt.Errorf("deleting chronology %d: %w", id, err)
	}
	return nil
}

// GetChronology loads a chronology with its faction name. CanEdit is left false.
func GetChronology(id int, db *sql.DB) (Entities.Chronology, error) {
	var ch Entities.Chronology
	err := db.QueryRow(`SELECT c.id, c.title, c.faction_id, f.name, c.free_format_date_id, c.episode_date_field, c.episode_description_field, c.created_by
		FROM chronologies c
		LEFT JOIN factions f ON f.id = c.faction_id
		WHERE c.id = ?`, id).Scan(&ch.Id, &ch.Title, &ch.FactionId, &ch.FactionName, &ch.FreeFormatDateId, &ch.EpisodeDateField, &ch.EpisodeDescriptionField, &ch.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return ch, ErrChronologyNotFound
	}
	if err != nil {
		return ch, fmt.Errorf("loading chronology %d: %w", id, err)
	}
	return ch, nil
}

// ListChronologies returns one page of chronologies ordered by title, optionally only those of
// one faction, and whether there are more.
func ListChronologies(factionID *int, page int, db *sql.DB) ([]Entities.ChronologyListItem, bool, error) {
	if page < 1 {
		page = 1
	}
	query := `SELECT c.id, c.title, c.faction_id, f.name FROM chronologies c LEFT JOIN factions f ON f.id = c.faction_id`
	args := []interface{}{}
	if factionID != nil {
		query += " WHERE c.faction_id = ?"
		args = append(args, *factionID)
	}
	query += " ORDER BY c.title, c.id LIMIT ? OFFSET ?"
	args = append(args, chronologyListPageSize+1, (page-1)*chronologyListPageSize)

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("listing chronologies: %w", err)
	}
	defer rows.Close()

	items := []Entities.ChronologyListItem{}
	for rows.Next() {
		var it Entities.ChronologyListItem
		if err := rows.Scan(&it.Id, &it.Title, &it.FactionId, &it.FactionName); err != nil {
			return nil, false, fmt.Errorf("scanning chronology: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("listing chronologies: %w", err)
	}
	hasMore := len(items) > chronologyListPageSize
	if hasMore {
		items = items[:chronologyListPageSize]
	}
	return items, hasMore, nil
}
