package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MaxPlaylistEntries     = 100
	maxPlaylistEntryURL    = 2048
	myPlaylistListPageSize = 50
)

var (
	ErrPlaylistNotFound      = errors.New("playlist not found")
	ErrPlaylistEntryNotFound = errors.New("playlist entry not found")
	ErrPlaylistNameLength    = errors.New("playlist name must be 1 to 255 characters")
	ErrPlaylistEntryTitle    = errors.New("track title must be at most 255 characters")
	ErrPlaylistEntryURL      = errors.New("track link must be an audio file or a link of the chosen streaming service")
	ErrPlaylistFull          = errors.New("playlist has the maximum number of tracks")
	ErrPlaylistMoveDirection = errors.New("direction must be up or down")
	ErrPlaylistNoEntries     = errors.New("no tracks to add")
)

// PlaylistRowError is a track that failed validation in a batch add; Row counts from 1.
type PlaylistRowError struct {
	Row int
	Err error
}

func (e *PlaylistRowError) Error() string { return fmt.Sprintf("track %d: %v", e.Row, e.Err) }

func (e *PlaylistRowError) Unwrap() error { return e.Err }

// PlaylistEntryInput is a track as it is added or updated. An empty title means "no title"; an
// empty SourceSite means a direct audio file, otherwise a streaming service as in a post's
// [audio source_site=...] tag.
type PlaylistEntryInput struct {
	Title      string
	Url        string
	SourceSite string
}

// ValidatePlaylistName checks that a playlist name is 1 to 255 characters after trimming.
func ValidatePlaylistName(name string) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(name)); n == 0 || n > 255 {
		return ErrPlaylistNameLength
	}
	return nil
}

// ValidatePlaylistEntry checks the track title length and that the link plays the way a post's
// [audio] tag would: a direct audio file, or a link of the chosen streaming service.
func ValidatePlaylistEntry(in PlaylistEntryInput) error {
	if utf8.RuneCountInString(strings.TrimSpace(in.Title)) > 255 {
		return ErrPlaylistEntryTitle
	}
	raw := strings.TrimSpace(in.Url)
	if raw == "" || len(raw) > maxPlaylistEntryURL || !IsValidAudioLink(strings.TrimSpace(in.SourceSite), raw) {
		return ErrPlaylistEntryURL
	}
	return nil
}

// PlaylistEditRights holds the two edit permissions of one user, so many playlists can be
// checked without a query each.
type PlaylistEditRights struct {
	UserID     int
	EditOwn    bool
	EditOthers bool
}

func LoadPlaylistEditRights(userID int, db *sql.DB) (PlaylistEditRights, error) {
	r := PlaylistEditRights{UserID: userID}
	if userID == 0 {
		return r, nil
	}
	var err error
	if r.EditOwn, err = HasPermission(userID, "edit_own_playlist", db); err != nil {
		return r, fmt.Errorf("checking edit_own_playlist: %w", err)
	}
	if r.EditOthers, err = HasPermission(userID, "edit_others_playlist", db); err != nil {
		return r, fmt.Errorf("checking edit_others_playlist: %w", err)
	}
	return r, nil
}

// CanEdit reports whether the user may change a playlist owned by ownerID (and its tracks and
// associations): edit_own_playlist for the owner, edit_others_playlist for everyone else.
func (r PlaylistEditRights) CanEdit(ownerID int) bool {
	if r.UserID == 0 {
		return false
	}
	if r.UserID == ownerID {
		return r.EditOwn
	}
	return r.EditOthers
}

// CanEditPlaylist is CanEdit for a single playlist.
func CanEditPlaylist(userID, ownerID int, db *sql.DB) (bool, error) {
	r, err := LoadPlaylistEditRights(userID, db)
	if err != nil {
		return false, err
	}
	return r.CanEdit(ownerID), nil
}

// CreatePlaylist stores a new empty playlist owned by userID and returns its id.
func CreatePlaylist(name string, userID int, db *sql.DB) (int, error) {
	if err := ValidatePlaylistName(name); err != nil {
		return 0, err
	}
	res, err := db.Exec("INSERT INTO playlists (name, created_by) VALUES (?, ?)", strings.TrimSpace(name), userID)
	if err != nil {
		return 0, fmt.Errorf("inserting playlist: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("reading playlist id: %w", err)
	}
	return int(id), nil
}

func RenamePlaylist(id int, name string, db *sql.DB) error {
	if err := ValidatePlaylistName(name); err != nil {
		return err
	}
	if _, err := db.Exec("UPDATE playlists SET name = ? WHERE id = ?", strings.TrimSpace(name), id); err != nil {
		return fmt.Errorf("renaming playlist %d: %w", id, err)
	}
	return nil
}

// DeletePlaylist removes a playlist; its tracks and associations go with it (cascade).
func DeletePlaylist(id int, db *sql.DB) error {
	if _, err := db.Exec("DELETE FROM playlists WHERE id = ?", id); err != nil {
		return fmt.Errorf("deleting playlist %d: %w", id, err)
	}
	return nil
}

// GetPlaylistOwner returns the id of the user who owns a playlist.
func GetPlaylistOwner(id int, db *sql.DB) (int, error) {
	var owner int
	err := db.QueryRow("SELECT created_by FROM playlists WHERE id = ?", id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPlaylistNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("loading playlist %d: %w", id, err)
	}
	return owner, nil
}

// GetPlaylist loads a playlist with its owner's name and its tracks in order. CanEdit is left false.
func GetPlaylist(id int, db *sql.DB) (Entities.Playlist, error) {
	p := Entities.Playlist{Entries: []Entities.PlaylistEntry{}}
	err := db.QueryRow(`SELECT p.id, p.name, p.created_by, u.username
		FROM playlists p JOIN users u ON u.id = p.created_by
		WHERE p.id = ?`, id).Scan(&p.Id, &p.Name, &p.CreatedBy, &p.OwnerName)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrPlaylistNotFound
	}
	if err != nil {
		return p, fmt.Errorf("loading playlist %d: %w", id, err)
	}
	rows, err := db.Query("SELECT id, title, url, source_site, position FROM playlist_entries WHERE playlist_id = ? ORDER BY position, id", id)
	if err != nil {
		return p, fmt.Errorf("loading tracks of playlist %d: %w", id, err)
	}
	defer rows.Close()
	for rows.Next() {
		var e Entities.PlaylistEntry
		if err := rows.Scan(&e.Id, &e.Title, &e.Url, &e.SourceSite, &e.Position); err != nil {
			return p, fmt.Errorf("scanning track: %w", err)
		}
		sourceSite := ""
		if e.SourceSite != nil {
			sourceSite = *e.SourceSite
		}
		e.PlayerHtml = RenderAudioPlayer(sourceSite, e.Url)
		p.Entries = append(p.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return p, fmt.Errorf("loading tracks of playlist %d: %w", id, err)
	}
	return p, nil
}

// ListMyPlaylists returns one page of a user's playlists ordered by name, each with its track
// count and all its associations, and whether there are more.
func ListMyPlaylists(userID, page int, db *sql.DB) ([]Entities.MyPlaylist, bool, error) {
	if page < 1 {
		page = 1
	}
	rows, err := db.Query(`SELECT p.id, p.name, (SELECT COUNT(*) FROM playlist_entries e WHERE e.playlist_id = p.id)
		FROM playlists p WHERE p.created_by = ?
		ORDER BY p.name, p.id LIMIT ? OFFSET ?`, userID, myPlaylistListPageSize+1, (page-1)*myPlaylistListPageSize)
	if err != nil {
		return nil, false, fmt.Errorf("listing playlists of user %d: %w", userID, err)
	}
	defer rows.Close()
	items := []Entities.MyPlaylist{}
	for rows.Next() {
		it := Entities.MyPlaylist{Associations: []Entities.PlaylistAssociation{}}
		if err := rows.Scan(&it.Id, &it.Name, &it.EntryCount); err != nil {
			return nil, false, fmt.Errorf("scanning playlist: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("listing playlists of user %d: %w", userID, err)
	}
	hasMore := len(items) > myPlaylistListPageSize
	if hasMore {
		items = items[:myPlaylistListPageSize]
	}
	if err := attachPlaylistAssociations(items, db); err != nil {
		return nil, false, err
	}
	return items, hasMore, nil
}

// attachPlaylistAssociations loads the associations of all the given playlists in one query.
func attachPlaylistAssociations(items []Entities.MyPlaylist, db *sql.DB) error {
	if len(items) == 0 {
		return nil
	}
	index := make(map[int]int, len(items))
	ids := make([]interface{}, len(items))
	for i, it := range items {
		index[it.Id] = i
		ids[i] = it.Id
	}
	query := associationSelect + " WHERE pa.playlist_id IN (?" + strings.Repeat(",?", len(ids)-1) + ") ORDER BY pa.id"
	assocs, err := queryAssociations(query, ids, db)
	if err != nil {
		return err
	}
	for _, a := range assocs {
		i := index[a.PlaylistId]
		a.CanRemove = a.Status != Entities.AssociationDeclined
		items[i].Associations = append(items[i].Associations, a.PlaylistAssociation)
	}
	return nil
}

// GetPlaylistEntryPlaylist returns the playlist a track belongs to.
func GetPlaylistEntryPlaylist(entryID int, db *sql.DB) (int, error) {
	var playlistID int
	err := db.QueryRow("SELECT playlist_id FROM playlist_entries WHERE id = ?", entryID).Scan(&playlistID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrPlaylistEntryNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("loading track %d: %w", entryID, err)
	}
	return playlistID, nil
}

func nullIfBlank(s string) interface{} {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return s
}

// sourceSiteValue stores a streaming service lower-cased, and NULL for a direct file.
func sourceSiteValue(sourceSite string) interface{} {
	return nullIfBlank(strings.ToLower(sourceSite))
}

// ValidatePlaylistRows checks each row of a batch add against the batch's source; a failure is a
// *PlaylistRowError naming the row.
func ValidatePlaylistRows(sourceSite string, rows []PlaylistEntryInput) error {
	if len(rows) == 0 {
		return ErrPlaylistNoEntries
	}
	for i, row := range rows {
		row.SourceSite = sourceSite
		if err := ValidatePlaylistEntry(row); err != nil {
			return &PlaylistRowError{Row: i + 1, Err: err}
		}
	}
	return nil
}

// AddPlaylistEntries appends tracks, all from one source, to the end of a playlist in the given
// order. Either every row is added or none is. Returns how many were added.
func AddPlaylistEntries(playlistID int, sourceSite string, rows []PlaylistEntryInput, db *sql.DB) (int, error) {
	if err := ValidatePlaylistRows(sourceSite, rows); err != nil {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	// Locking the playlist row keeps two concurrent adds from both passing the cap check.
	var locked int
	if err := tx.QueryRow("SELECT id FROM playlists WHERE id = ? FOR UPDATE", playlistID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPlaylistNotFound
		}
		return 0, fmt.Errorf("locking playlist %d: %w", playlistID, err)
	}
	var count, maxPos int
	if err := tx.QueryRow("SELECT COUNT(*), COALESCE(MAX(position), 0) FROM playlist_entries WHERE playlist_id = ?", playlistID).Scan(&count, &maxPos); err != nil {
		return 0, fmt.Errorf("counting tracks of playlist %d: %w", playlistID, err)
	}
	if count+len(rows) > MaxPlaylistEntries {
		return 0, ErrPlaylistFull
	}
	placeholders := make([]string, len(rows))
	args := make([]interface{}, 0, len(rows)*5)
	for i, row := range rows {
		placeholders[i] = "(?, ?, ?, ?, ?)"
		args = append(args, playlistID, nullIfBlank(row.Title), strings.TrimSpace(row.Url), sourceSiteValue(sourceSite), maxPos+i+1)
	}
	if _, err := tx.Exec("INSERT INTO playlist_entries (playlist_id, title, url, source_site, position) VALUES "+strings.Join(placeholders, ", "), args...); err != nil {
		return 0, fmt.Errorf("inserting tracks: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("committing tracks: %w", err)
	}
	return len(rows), nil
}

func UpdatePlaylistEntry(entryID int, in PlaylistEntryInput, db *sql.DB) error {
	if err := ValidatePlaylistEntry(in); err != nil {
		return err
	}
	if _, err := db.Exec("UPDATE playlist_entries SET title = ?, url = ?, source_site = ? WHERE id = ?",
		nullIfBlank(in.Title), strings.TrimSpace(in.Url), sourceSiteValue(in.SourceSite), entryID); err != nil {
		return fmt.Errorf("updating track %d: %w", entryID, err)
	}
	return nil
}

func DeletePlaylistEntry(entryID int, db *sql.DB) error {
	if _, err := db.Exec("DELETE FROM playlist_entries WHERE id = ?", entryID); err != nil {
		return fmt.Errorf("deleting track %d: %w", entryID, err)
	}
	return nil
}

// MovePlaylistEntry swaps a track with its neighbour above ("up") or below ("down"). Moving the
// first track up or the last one down changes nothing.
func MovePlaylistEntry(entryID int, direction string, db *sql.DB) error {
	cmp, order := "<", "DESC"
	switch direction {
	case "up":
	case "down":
		cmp, order = ">", "ASC"
	default:
		return ErrPlaylistMoveDirection
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()

	var playlistID, position int
	err = tx.QueryRow("SELECT playlist_id, position FROM playlist_entries WHERE id = ? FOR UPDATE", entryID).Scan(&playlistID, &position)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPlaylistEntryNotFound
	}
	if err != nil {
		return fmt.Errorf("loading track %d: %w", entryID, err)
	}
	var neighbourID, neighbourPos int
	err = tx.QueryRow("SELECT id, position FROM playlist_entries WHERE playlist_id = ? AND position "+cmp+" ? ORDER BY position "+order+", id "+order+" LIMIT 1 FOR UPDATE",
		playlistID, position).Scan(&neighbourID, &neighbourPos)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading neighbour of track %d: %w", entryID, err)
	}
	if _, err := tx.Exec("UPDATE playlist_entries SET position = ? WHERE id = ?", neighbourPos, entryID); err != nil {
		return fmt.Errorf("moving track %d: %w", entryID, err)
	}
	if _, err := tx.Exec("UPDATE playlist_entries SET position = ? WHERE id = ?", position, neighbourID); err != nil {
		return fmt.Errorf("moving track %d: %w", neighbourID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing track move: %w", err)
	}
	return nil
}
