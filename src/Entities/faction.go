package Entities

type Faction struct {
	Id                 int                 `json:"id"`
	Name               string              `json:"name"`
	ParentId           *int                `json:"parent_id"`
	Level              int                 `json:"level"`
	Description        *string             `json:"description"`
	Icon               *string             `json:"icon"`
	ShowOnProfile      bool                `json:"show_on_profile"`
	Characters         []CharacterListItem `json:"characters"`
	FactionStatus      FactionStatus       `json:"faction_status"`
	FactionSettingName *string             `json:"faction_setting_name"`
	FreeFormatDateId   *int                `json:"free_format_date_id"`
	CharacterListOrder *int                `json:"character_list_order"`
}

type ClaimFactionResponse struct {
	Id            int              `json:"id"`
	Name          string           `json:"name"`
	ParentId      *int             `json:"parent_id"`
	Level         int              `json:"level"`
	Description   *string          `json:"description"`
	Icon          *string          `json:"icon"`
	ShowOnProfile bool             `json:"show_on_profile"`
	FactionStatus FactionStatus    `json:"faction_status"`
	Claims        []CharacterClaim `json:"claims"`
}

type FactionInfo struct {
	Id    int    `json:"id"`
	Name  string `json:"name"`
	Level int    `json:"level"`
}

// FactionPage is a faction as its public page shows it.
type FactionPage struct {
	Id              int     `json:"id"`
	Name            string  `json:"name"`
	Level           int     `json:"level"`
	Icon            *string `json:"icon"`
	DescriptionHtml string  `json:"description_html"`
	// Description is the BBCode source, for the edit form.
	Description   string        `json:"description"`
	ParentId      *int          `json:"parent_id"`
	ParentName    *string       `json:"parent_name"`
	FactionStatus FactionStatus `json:"faction_status"`
}

// FactionTopic is a general or lore topic linked to a faction, or a candidate for linking.
type FactionTopic struct {
	Id           int64     `json:"id"`
	Name         string    `json:"name"`
	Type         TopicType `json:"type"`
	SubforumId   int       `json:"subforum_id"`
	SubforumName string    `json:"subforum_name"`
}

type FactionShort struct {
	Id   int    `json:"id"`
	Name string `json:"name"`
}

type FactionStatus int

const (
	FactionActive   FactionStatus = 0
	FactionInactive FactionStatus = 1
	FactionPending  FactionStatus = 2
)
