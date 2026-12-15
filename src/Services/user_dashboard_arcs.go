package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"fmt"
)

// attachFactionArcs loads the active arcs of every faction, then their scene counts and game masters, with one
// query each.
func attachFactionArcs(byID map[int]*Entities.DashboardFaction, ids, readable []int, db *sql.DB) error {
	args := appendInts(nil, ids)
	args = append(args, Entities.ActiveArc, dashboardFactionItemLimit)
	rows, err := db.Query(`
		SELECT faction_id, id, title, description, image_url FROM (
			SELECT af.faction_id, a.id, a.title, a.description, a.image_url,
			       ROW_NUMBER() OVER (PARTITION BY af.faction_id ORDER BY a.title, a.id) AS rn
			FROM arc_factions af
			JOIN arcs a ON a.id = af.arc_id
			WHERE af.faction_id IN (`+inPlaceholders(len(ids))+`) AND a.status = ?
		) ranked
		WHERE rn <= ?
		ORDER BY faction_id, title, id`, args...)
	if err != nil {
		return fmt.Errorf("listing arcs of factions: %w", err)
	}
	defer rows.Close()
	// An arc linked to several of the character's factions appears in each; keep every copy's position.
	type arcRef struct{ factionID, index int }
	refs := map[int][]arcRef{}
	for rows.Next() {
		var factionID int
		arc := Entities.DashboardArc{GameMasters: []string{}}
		if err := rows.Scan(&factionID, &arc.Id, &arc.Title, &arc.Description, &arc.ImageURL); err != nil {
			return fmt.Errorf("scanning arc: %w", err)
		}
		if f := byID[factionID]; f != nil {
			refs[arc.Id] = append(refs[arc.Id], arcRef{factionID, len(f.Arcs)})
			f.Arcs = append(f.Arcs, arc)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading arcs of factions: %w", err)
	}
	if len(refs) == 0 {
		return nil
	}
	arcIDs := make([]int, 0, len(refs))
	for id := range refs {
		arcIDs = append(arcIDs, id)
	}
	update := func(arcID int, apply func(a *Entities.DashboardArc)) {
		for _, r := range refs[arcID] {
			apply(&byID[r.factionID].Arcs[r.index])
		}
	}
	if err := loadArcSceneCounts(arcIDs, readable, update, db); err != nil {
		return err
	}
	return loadArcGameMasters(arcIDs, update, db)
}

// loadArcSceneCounts counts each arc's scenes, and the active ones among them, that are not deleted and are in a
// subforum the viewer can read.
func loadArcSceneCounts(arcIDs, readable []int, update func(int, func(*Entities.DashboardArc)), db *sql.DB) error {
	if len(readable) == 0 {
		return nil
	}
	args := []interface{}{Entities.ActiveEpisode}
	args = appendInts(args, arcIDs)
	args = append(args, Entities.DeletedTopic)
	args = appendInts(args, readable)
	rows, err := db.Query(`
		SELECT ae.arc_id, COUNT(*), COALESCE(SUM(eb.episode_status = ?), 0)
		FROM arc_episodes ae
		JOIN episode_base eb ON eb.id = ae.episode_id
		JOIN topics t ON t.id = eb.topic_id
		WHERE ae.arc_id IN (`+inPlaceholders(len(arcIDs))+`) AND t.status != ?
		  AND t.subforum_id IN (`+inPlaceholders(len(readable))+`)
		GROUP BY ae.arc_id`, args...)
	if err != nil {
		return fmt.Errorf("counting arc scenes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var arcID, total, open int
		if err := rows.Scan(&arcID, &total, &open); err != nil {
			return fmt.Errorf("scanning arc scene count: %w", err)
		}
		update(arcID, func(a *Entities.DashboardArc) { a.TotalScenes, a.OpenScenes = total, open })
	}
	return rows.Err()
}

func loadArcGameMasters(arcIDs []int, update func(int, func(*Entities.DashboardArc)), db *sql.DB) error {
	rows, err := db.Query(`
		SELECT agm.arc_id, u.username
		FROM arc_game_masters agm
		JOIN users u ON u.id = agm.user_id
		WHERE agm.arc_id IN (`+inPlaceholders(len(arcIDs))+`)
		ORDER BY u.username`, appendInts(nil, arcIDs)...)
	if err != nil {
		return fmt.Errorf("listing arc game masters: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var arcID int
		var name string
		if err := rows.Scan(&arcID, &name); err != nil {
			return fmt.Errorf("scanning arc game master: %w", err)
		}
		update(arcID, func(a *Entities.DashboardArc) { a.GameMasters = append(a.GameMasters, name) })
	}
	return rows.Err()
}
