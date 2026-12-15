package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ListSubforumCreatePermissions returns, for every subforum where the user may create some kind of topic, which
// kinds. It applies the same rules as GetSubforumPermissions (role permissions, plus general, scene and lore topics
// for members of a private subforum) for all subforums at once.
func ListSubforumCreatePermissions(userID int, db *sql.DB) ([]Entities.SubforumCreatePermissions, error) {
	bySubforum := map[int]*Entities.SubforumCreatePermissions{}
	get := func(id int) *Entities.SubforumCreatePermissions {
		if bySubforum[id] == nil {
			bySubforum[id] = &Entities.SubforumCreatePermissions{SubforumId: id}
		}
		return bySubforum[id]
	}
	if err := applyRoleCreatePermissions(userID, get, db); err != nil {
		return nil, err
	}
	if err := applyPrivateCreatePermissions(userID, get, db); err != nil {
		return nil, err
	}
	list := make([]Entities.SubforumCreatePermissions, 0, len(bySubforum))
	for _, p := range bySubforum {
		list = append(list, *p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].SubforumId < list[j].SubforumId })
	return list, nil
}

func applyRoleCreatePermissions(userID int, get func(int) *Entities.SubforumCreatePermissions, db *sql.DB) error {
	rows, err := db.Query(`
		SELECT DISTINCT rp.permission
		FROM role_permission rp
		WHERE rp.type = 1 AND rp.permission LIKE 'subforum\_create\_%'
		  AND rp.role_id IN (SELECT role_id FROM user_role WHERE user_id = ?)`, userID)
	if err != nil {
		return fmt.Errorf("loading create permissions of user %d: %w", userID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var permission string
		if err := rows.Scan(&permission); err != nil {
			return fmt.Errorf("scanning create permission: %w", err)
		}
		name, idText, ok := strings.Cut(permission, ":")
		id, err := strconv.Atoi(idText)
		if !ok || err != nil {
			continue
		}
		p := get(id)
		switch name {
		case "subforum_create_general_topic":
			p.General = true
		case "subforum_create_episode_topic":
			p.Episode = true
		case "subforum_create_character_topic":
			p.Character = true
		case "subforum_create_wanted_character_topic":
			p.WantedCharacter = true
		case "subforum_create_lore_topic":
			p.Lore = true
		}
	}
	return rows.Err()
}

// applyPrivateCreatePermissions mirrors ApplyPrivateSubforumPermissions: members of a private subforum may create
// general, scene and lore topics in it.
func applyPrivateCreatePermissions(userID int, get func(int) *Entities.SubforumCreatePermissions, db *sql.DB) error {
	rows, err := db.Query(`
		SELECT psu.subforum_id
		FROM private_subforum_users psu
		JOIN subforums s ON s.id = psu.subforum_id
		WHERE psu.user_id = ? AND s.is_private = 1`, userID)
	if err != nil {
		return fmt.Errorf("loading private subforums of user %d: %w", userID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scanning private subforum: %w", err)
		}
		p := get(id)
		p.General, p.Episode, p.Lore = true, true, true
	}
	return rows.Err()
}
