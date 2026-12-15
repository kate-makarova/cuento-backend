package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
)

const (
	dashboardEpisodePageSize = 50
	// dashboardFactionItemLimit caps the new scenes and the linked topics shown per faction.
	dashboardFactionItemLimit = 20
)

var ErrDashboardNotOwner = errors.New("the character or mask does not belong to the user")

// dashboardNotViewedSQL is 1 when the viewer has not seen the latest post of topic t (joined user_topic_view utv).
const dashboardNotViewedSQL = `(utv.post_id IS NULL OR utv.post_id < (SELECT MAX(p.id) FROM posts p
	WHERE p.topic_id = t.id AND (p.is_deleted IS NULL OR p.is_deleted = 0)))`

// dashboardSinceSQL is the viewer's previous login; users who have not logged in since the column was
// added see the last week.
const dashboardSinceSQL = `(SELECT COALESCE(date_previous_login, NOW() - INTERVAL 7 DAY) FROM users WHERE id = ?)`

// RecordLogin keeps the user's last visit before this login, so the dashboard can show what is new since then.
func RecordLogin(userID int, db *sql.DB) error {
	if _, err := db.Exec("UPDATE users SET date_previous_login = date_last_visit WHERE id = ?", userID); err != nil {
		return fmt.Errorf("recording login of user %d: %w", userID, err)
	}
	return nil
}

// ListDashboardTabs returns the user's active characters, then their masks that play in an active scene. A
// character's picture is its own avatar or, as usual, its main profile's.
func ListDashboardTabs(userID int, db *sql.DB) ([]Entities.DashboardTab, error) {
	tabs := []Entities.DashboardTab{}
	characters, err := queryDashboardTabs(db, Entities.DashboardCharacterTab, `
		SELECT cb.id, cb.name,
		       COALESCE(NULLIF(cb.avatar, ''),
		                (SELECT NULLIF(cpb.avatar, '') FROM character_profile_base cpb
		                 WHERE cpb.character_id = cb.id AND (cpb.is_mask IS NULL OR cpb.is_mask = 0)
		                 ORDER BY cpb.id LIMIT 1))
		FROM character_base cb
		WHERE cb.user_id = ? AND cb.character_status = ?
		ORDER BY cb.name, cb.id`, userID, Entities.ActiveCharacter)
	if err != nil {
		return nil, fmt.Errorf("listing characters of user %d: %w", userID, err)
	}
	masks, err := queryDashboardTabs(db, Entities.DashboardMaskTab, `
		SELECT cpb.id, cpb.mask_name, NULLIF(cpb.avatar, '') FROM character_profile_base cpb
		WHERE cpb.user_id = ? AND cpb.is_mask = 1 AND (cpb.is_archived IS NULL OR cpb.is_archived = 0)
		  AND EXISTS (SELECT 1 FROM episode_mask em
		              JOIN episode_base eb ON eb.id = em.episode_id
		              JOIN topics t ON t.id = eb.topic_id
		              WHERE em.mask_id = cpb.id AND eb.episode_status = ? AND t.status != ?)
		ORDER BY cpb.mask_name, cpb.id`, userID, Entities.ActiveEpisode, Entities.DeletedTopic)
	if err != nil {
		return nil, fmt.Errorf("listing masks of user %d: %w", userID, err)
	}
	tabs = append(tabs, characters...)
	return append(tabs, masks...), nil
}

func queryDashboardTabs(db *sql.DB, kind Entities.DashboardTabKind, query string, args ...interface{}) ([]Entities.DashboardTab, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tabs := []Entities.DashboardTab{}
	for rows.Next() {
		tab := Entities.DashboardTab{Kind: kind}
		var name sql.NullString
		if err := rows.Scan(&tab.Id, &name, &tab.Avatar); err != nil {
			return nil, fmt.Errorf("scanning tab: %w", err)
		}
		tab.Name = name.String
		tabs = append(tabs, tab)
	}
	return tabs, rows.Err()
}

// CheckDashboardOwner returns ErrDashboardNotOwner unless the character or mask exists and belongs to the user.
func CheckDashboardOwner(kind Entities.DashboardTabKind, id int, userID int, db *sql.DB) error {
	query := "SELECT COUNT(*) FROM character_base WHERE id = ? AND user_id = ?"
	if kind == Entities.DashboardMaskTab {
		query = "SELECT COUNT(*) FROM character_profile_base WHERE id = ? AND user_id = ? AND is_mask = 1"
	}
	var n int
	if err := db.QueryRow(query, id, userID).Scan(&n); err != nil {
		return fmt.Errorf("checking owner of %s %d: %w", kind, id, err)
	}
	if n == 0 {
		return ErrDashboardNotOwner
	}
	return nil
}

// ListDashboardEpisodes returns one page of the scenes with the given status that a character or mask plays
// in, most recently active first, leaving out deleted scenes and subforums the viewer cannot read.
func ListDashboardEpisodes(kind Entities.DashboardTabKind, id int, status Entities.EpisodeStatus, viewerID, page int, db *sql.DB) ([]Entities.DashboardEpisode, bool, error) {
	if page < 1 {
		page = 1
	}
	readable, err := GetVisibleSubforums(viewerID, "subforum_read", db)
	if err != nil {
		return nil, false, fmt.Errorf("loading readable subforums: %w", err)
	}
	if len(readable) == 0 {
		return []Entities.DashboardEpisode{}, false, nil
	}
	participants := "SELECT episode_id FROM episode_character WHERE character_id = ?"
	if kind == Entities.DashboardMaskTab {
		participants = "SELECT episode_id FROM episode_mask WHERE mask_id = ?"
	}
	args := []interface{}{viewerID, id, status, Entities.DeletedTopic}
	args = appendInts(args, readable)
	args = append(args, dashboardEpisodePageSize+1, (page-1)*dashboardEpisodePageSize)
	rows, err := db.Query(`
		SELECT eb.id, t.id, t.name, eb.episode_status, t.date_last_post, u.username, `+dashboardNotViewedSQL+`
		FROM episode_base eb
		JOIN topics t ON t.id = eb.topic_id
		LEFT JOIN users u ON u.id = t.last_post_author_user_id
		LEFT JOIN user_topic_view utv ON utv.topic_id = t.id AND utv.user_id = ?
		WHERE eb.id IN (`+participants+`) AND eb.episode_status = ? AND t.status != ?
		  AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
		ORDER BY t.date_last_post DESC, t.id DESC
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, false, fmt.Errorf("listing scenes of %s %d: %w", kind, id, err)
	}
	defer rows.Close()
	items := []Entities.DashboardEpisode{}
	for rows.Next() {
		var e Entities.DashboardEpisode
		if err := scanDashboardEpisode(rows, &e); err != nil {
			return nil, false, err
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("reading scenes of %s %d: %w", kind, id, err)
	}
	hasMore := len(items) > dashboardEpisodePageSize
	if hasMore {
		items = items[:dashboardEpisodePageSize]
	}
	return items, hasMore, nil
}

// scanDashboardEpisode scans the episode columns of a row, after any leading columns given in prefix.
func scanDashboardEpisode(rows *sql.Rows, e *Entities.DashboardEpisode, prefix ...interface{}) error {
	dest := append(prefix, &e.EpisodeId, &e.TopicId, &e.Name, &e.Status, &e.DateLastPost, &e.LastPostAuthorUsername, &e.NotViewed)
	if err := rows.Scan(dest...); err != nil {
		return fmt.Errorf("scanning scene: %w", err)
	}
	return nil
}

// ListDashboardFactions returns the character's active factions, each with its active arcs, the scenes created
// since the viewer's previous login that any character of the faction plays in, and its linked general and lore
// topics.
func ListDashboardFactions(characterID, viewerID int, db *sql.DB) ([]Entities.DashboardFaction, error) {
	factions, err := loadCharacterFactions(characterID, db)
	if err != nil || len(factions) == 0 {
		return factions, err
	}
	readable, err := GetVisibleSubforums(viewerID, "subforum_read", db)
	if err != nil {
		return nil, fmt.Errorf("loading readable subforums: %w", err)
	}
	byID := make(map[int]*Entities.DashboardFaction, len(factions))
	ids := make([]int, len(factions))
	for i := range factions {
		byID[factions[i].Id] = &factions[i]
		ids[i] = factions[i].Id
	}
	// Arcs are visible to every logged-in user; only their scene counts depend on subforum access.
	if err := attachFactionArcs(byID, ids, readable, db); err != nil {
		return nil, err
	}
	if len(readable) == 0 {
		return factions, nil
	}
	if err := attachFactionNewEpisodes(byID, ids, readable, viewerID, db); err != nil {
		return nil, err
	}
	if err := attachFactionTopics(byID, ids, readable, viewerID, db); err != nil {
		return nil, err
	}
	return factions, nil
}

func loadCharacterFactions(characterID int, db *sql.DB) ([]Entities.DashboardFaction, error) {
	rows, err := db.Query(`
		SELECT DISTINCT f.id, f.name, f.icon, f.level
		FROM character_faction cf
		JOIN factions f ON f.id = cf.faction_id
		WHERE cf.character_id = ? AND f.faction_status = ?
		ORDER BY f.level, f.name, f.id`, characterID, Entities.FactionActive)
	if err != nil {
		return nil, fmt.Errorf("listing factions of character %d: %w", characterID, err)
	}
	defer rows.Close()
	factions := []Entities.DashboardFaction{}
	for rows.Next() {
		f := Entities.DashboardFaction{
			Arcs: []Entities.DashboardArc{}, NewEpisodes: []Entities.DashboardEpisode{}, Topics: []Entities.DashboardTopic{},
		}
		var level int
		if err := rows.Scan(&f.Id, &f.Name, &f.Icon, &level); err != nil {
			return nil, fmt.Errorf("scanning faction: %w", err)
		}
		factions = append(factions, f)
	}
	return factions, rows.Err()
}

// attachFactionNewEpisodes loads, in one query for all factions, the newest scenes created since the viewer's
// previous login in which any character of the faction plays.
func attachFactionNewEpisodes(byID map[int]*Entities.DashboardFaction, ids, readable []int, viewerID int, db *sql.DB) error {
	args := appendInts(nil, ids)
	args = append(args, viewerID, Entities.DeletedTopic)
	args = appendInts(args, readable)
	args = append(args, viewerID, dashboardFactionItemLimit)
	rows, err := db.Query(`
		SELECT faction_id, episode_id, topic_id, name, episode_status, date_last_post, username, not_viewed FROM (
			SELECT fe.faction_id, eb.id AS episode_id, t.id AS topic_id, t.name, eb.episode_status, t.date_last_post,
			       u.username, `+dashboardNotViewedSQL+` AS not_viewed, t.date_created,
			       ROW_NUMBER() OVER (PARTITION BY fe.faction_id ORDER BY t.date_created DESC, t.id DESC) AS rn
			FROM (SELECT DISTINCT cf.faction_id, ec.episode_id
			      FROM character_faction cf
			      JOIN episode_character ec ON ec.character_id = cf.character_id
			      WHERE cf.faction_id IN (`+inPlaceholders(len(ids))+`)) fe
			JOIN episode_base eb ON eb.id = fe.episode_id
			JOIN topics t ON t.id = eb.topic_id
			LEFT JOIN users u ON u.id = t.last_post_author_user_id
			LEFT JOIN user_topic_view utv ON utv.topic_id = t.id AND utv.user_id = ?
			WHERE t.status != ? AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
			  AND t.date_created > `+dashboardSinceSQL+`
		) ranked
		WHERE rn <= ?
		ORDER BY faction_id, date_created DESC, topic_id DESC`, args...)
	if err != nil {
		return fmt.Errorf("listing new scenes of factions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var factionID int
		var e Entities.DashboardEpisode
		if err := scanDashboardEpisode(rows, &e, &factionID); err != nil {
			return err
		}
		if f := byID[factionID]; f != nil {
			f.NewEpisodes = append(f.NewEpisodes, e)
		}
	}
	return rows.Err()
}

// attachFactionTopics loads, in one query for all factions, the linked general and lore topics with the most
// recent activity.
func attachFactionTopics(byID map[int]*Entities.DashboardFaction, ids, readable []int, viewerID int, db *sql.DB) error {
	args := []interface{}{viewerID}
	args = appendInts(args, ids)
	args = append(args, Entities.DeletedTopic)
	args = appendInts(args, readable)
	args = append(args, dashboardFactionItemLimit)
	rows, err := db.Query(`
		SELECT faction_id, topic_id, name, type, date_last_post, not_viewed FROM (
			SELECT ft.faction_id, t.id AS topic_id, t.name, t.type, t.date_last_post, `+dashboardNotViewedSQL+` AS not_viewed,
			       ROW_NUMBER() OVER (PARTITION BY ft.faction_id ORDER BY t.date_last_post DESC, t.id DESC) AS rn
			FROM faction_topics ft
			JOIN topics t ON t.id = ft.topic_id
			LEFT JOIN user_topic_view utv ON utv.topic_id = t.id AND utv.user_id = ?
			WHERE ft.faction_id IN (`+inPlaceholders(len(ids))+`) AND t.status != ?
			  AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
		) ranked
		WHERE rn <= ?
		ORDER BY faction_id, date_last_post DESC, topic_id DESC`, args...)
	if err != nil {
		return fmt.Errorf("listing topics of factions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var factionID int
		var tp Entities.DashboardTopic
		if err := rows.Scan(&factionID, &tp.TopicId, &tp.Name, &tp.Type, &tp.DateLastPost, &tp.NotViewed); err != nil {
			return fmt.Errorf("scanning faction topic: %w", err)
		}
		if f := byID[factionID]; f != nil {
			f.Topics = append(f.Topics, tp)
		}
	}
	return rows.Err()
}
