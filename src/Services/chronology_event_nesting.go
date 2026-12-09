package Services

import (
	"cuento-backend/src/Entities"
	"database/sql"
	"errors"
	"fmt"
)

// chronologyMaxEventLevel is the deepest level an event can sit at: top-level events are level
// 0, so events nest three levels deep. An event group needs room for children, so it sits at
// most one level above this.
const chronologyMaxEventLevel = 2

// chronologyEventGroupLimit caps the event groups the event form can offer as parents.
const chronologyEventGroupLimit = 500

var (
	ErrEventParentNotFound = errors.New("parent event group not found")
	ErrEventParentNotGroup = errors.New("the parent event is not an event group")
	ErrEventParentCycle    = errors.New("an event group cannot be placed inside itself")
	ErrEventTooDeep        = errors.New("events can be nested at most three levels deep")
	ErrEventGroupHasEvents = errors.New("an event group with events inside cannot stop being a group")
)

// chronologyEventPlacement is what placing an event depends on besides the event itself.
type chronologyEventPlacement struct {
	parentLevel    *int // nil when the event goes to the top level
	parentIsGroup  bool
	insideSelf     bool // the parent is the event itself or nested in it
	subtreeHeight  int  // how many levels of events are nested in the event
	hasDescendants bool
	eventIsGroup   bool
}

// chronologyEventLevel decides an event's level from where it is placed, or says why it cannot
// go there.
func chronologyEventLevel(p chronologyEventPlacement) (int, error) {
	if p.hasDescendants && !p.eventIsGroup {
		return 0, ErrEventGroupHasEvents
	}
	if p.parentLevel == nil {
		return 0, nil
	}
	if !p.parentIsGroup {
		return 0, ErrEventParentNotGroup
	}
	if p.insideSelf {
		return 0, ErrEventParentCycle
	}
	level := *p.parentLevel + 1
	maxOwnLevel := chronologyMaxEventLevel
	if p.eventIsGroup {
		maxOwnLevel--
	}
	if level > maxOwnLevel || level+p.subtreeHeight > chronologyMaxEventLevel {
		return 0, ErrEventTooDeep
	}
	return level, nil
}

// placeChronologyEvent checks the event's parent group (which must be in the same chronology)
// and returns the event's level. eventID is 0 for a new event.
func placeChronologyEvent(db DBExecutor, chronologyID int, eventID int64, in ChronologyEventInput) (int, error) {
	p := chronologyEventPlacement{eventIsGroup: in.IsEventGroup}
	var descendants []chronologyEventDescendant
	if eventID != 0 {
		var err error
		if descendants, err = chronologyEventDescendants(db, eventID); err != nil {
			return 0, err
		}
		p.hasDescendants = len(descendants) > 0
		for _, d := range descendants {
			p.subtreeHeight = max(p.subtreeHeight, d.depth)
		}
	}
	if in.ParentEventGroup != nil {
		parentID := *in.ParentEventGroup
		var level int
		err := db.QueryRow("SELECT level, is_event_group FROM chronology_events WHERE id = ? AND chronology_id = ?",
			parentID, chronologyID).Scan(&level, &p.parentIsGroup)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrEventParentNotFound
		}
		if err != nil {
			return 0, fmt.Errorf("loading parent group %d: %w", parentID, err)
		}
		p.parentLevel = &level
		p.insideSelf = parentID == eventID
		for _, d := range descendants {
			p.insideSelf = p.insideSelf || d.id == parentID
		}
	}
	return chronologyEventLevel(p)
}

// chronologyEventDescendant is an event nested in another, depth levels below it.
type chronologyEventDescendant struct {
	id    int64
	depth int
}

// chronologyEventDescendants returns every event nested in eventID, at any depth.
func chronologyEventDescendants(db DBExecutor, eventID int64) ([]chronologyEventDescendant, error) {
	rows, err := db.Query(`WITH RECURSIVE d (id, depth) AS (
			SELECT id, 1 FROM chronology_events WHERE parent_event_group = ?
			UNION ALL
			SELECT ce.id, d.depth + 1 FROM chronology_events ce JOIN d ON ce.parent_event_group = d.id
			WHERE d.depth < ?
		) SELECT id, depth FROM d`, eventID, chronologyMaxEventLevel+1)
	if err != nil {
		return nil, fmt.Errorf("loading events nested in %d: %w", eventID, err)
	}
	defer rows.Close()
	var out []chronologyEventDescendant
	for rows.Next() {
		var d chronologyEventDescendant
		if err := rows.Scan(&d.id, &d.depth); err != nil {
			return nil, fmt.Errorf("scanning nested event: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("loading events nested in %d: %w", eventID, err)
	}
	return out, nil
}

// relevelChronologyEventDescendants sets the levels of the events nested in a moved event: one
// batched update per depth.
func relevelChronologyEventDescendants(tx *sql.Tx, eventID int64, level int) error {
	descendants, err := chronologyEventDescendants(tx, eventID)
	if err != nil {
		return err
	}
	byDepth := map[int][]interface{}{}
	for _, d := range descendants {
		byDepth[d.depth] = append(byDepth[d.depth], d.id)
	}
	for depth, ids := range byDepth {
		args := append([]interface{}{level + depth}, ids...)
		if _, err := tx.Exec("UPDATE chronology_events SET level = ? WHERE id IN ("+inPlaceholders(len(ids))+")", args...); err != nil {
			return fmt.Errorf("updating levels of events nested in %d: %w", eventID, err)
		}
	}
	return nil
}

// GetChronologyEventGroups lists a chronology's event groups in tree order (each group followed
// by the groups inside it), oldest first, for the event form's parent picker.
func GetChronologyEventGroups(chronologyID int, db *sql.DB) ([]Entities.ChronologyEventGroup, error) {
	rows, err := db.Query(`SELECT id, COALESCE(title, ''), level, parent_event_group FROM chronology_events
		WHERE chronology_id = ? AND is_event_group = 1
		ORDER BY date_sort IS NULL, date_sort, id
		LIMIT ?`, chronologyID, chronologyEventGroupLimit)
	if err != nil {
		return nil, fmt.Errorf("listing event groups of chronology %d: %w", chronologyID, err)
	}
	defer rows.Close()
	var groups []Entities.ChronologyEventGroup
	for rows.Next() {
		var g Entities.ChronologyEventGroup
		if err := rows.Scan(&g.Id, &g.Title, &g.Level, &g.ParentEventGroup); err != nil {
			return nil, fmt.Errorf("scanning event group: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing event groups of chronology %d: %w", chronologyID, err)
	}
	return orderEventGroupsAsTree(groups), nil
}

// orderEventGroupsAsTree puts each group right after its parent, keeping the given order among
// siblings. A group whose parent is not in the list is treated as top level.
func orderEventGroupsAsTree(groups []Entities.ChronologyEventGroup) []Entities.ChronologyEventGroup {
	present := make(map[int64]bool, len(groups))
	for _, g := range groups {
		present[g.Id] = true
	}
	children := map[int64][]Entities.ChronologyEventGroup{}
	var roots []Entities.ChronologyEventGroup
	for _, g := range groups {
		if g.ParentEventGroup != nil && present[*g.ParentEventGroup] {
			children[*g.ParentEventGroup] = append(children[*g.ParentEventGroup], g)
		} else {
			roots = append(roots, g)
		}
	}
	out := make([]Entities.ChronologyEventGroup, 0, len(groups))
	var walk func(list []Entities.ChronologyEventGroup)
	walk = func(list []Entities.ChronologyEventGroup) {
		for _, g := range list {
			out = append(out, g)
			walk(children[g.Id])
		}
	}
	walk(roots)
	return out
}

// nestChronologyEvents builds the event tree from a page's top-level events and the events
// nested in them, both already in display order. A nested event whose parent is not present
// (hidden from the viewer) is left out with it.
func nestChronologyEvents(top, nested []Entities.ChronologyEvent) []Entities.ChronologyEvent {
	children := map[int64][]Entities.ChronologyEvent{}
	for _, ev := range nested {
		if ev.ParentEventGroup != nil {
			children[*ev.ParentEventGroup] = append(children[*ev.ParentEventGroup], ev)
		}
	}
	var attach func(list []Entities.ChronologyEvent) []Entities.ChronologyEvent
	attach = func(list []Entities.ChronologyEvent) []Entities.ChronologyEvent {
		out := make([]Entities.ChronologyEvent, len(list))
		for i, ev := range list {
			ev.Children = attach(children[ev.Id])
			out[i] = ev
		}
		return out
	}
	return attach(top)
}
