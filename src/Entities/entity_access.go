package Entities

// EntityAccessFlags tell the UI what the viewer may do with one chronology, playlist, map or
// faction.
type EntityAccessFlags struct {
	CanEdit         bool `json:"can_edit"`
	CanDelete       bool `json:"can_delete"`
	CanManageAccess bool `json:"can_manage_access"`
}

// TopicEntityAccess names the character, wanted character or scene behind a topic, for the
// access panel on the topic page.
type TopicEntityAccess struct {
	EntityType      string `json:"entity_type"`
	EntityID        int    `json:"entity_id"`
	CanManageAccess bool   `json:"can_manage_access"`
	// CanChangeStatus is set for scenes only: the viewer takes part in it or holds change_status.
	CanChangeStatus bool `json:"can_change_status"`
}
