package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"errors"
	"strings"
	"testing"
)

var chronologyTestTemplate = []Entities.CustomFieldConfig{
	{MachineFieldName: "ep_date", FieldType: "free_format_date"},
	{MachineFieldName: "ep_summary", FieldType: "text"},
	{MachineFieldName: "ep_tagline", FieldType: "string"},
	{MachineFieldName: "ep_count", FieldType: "int"},
}

func TestValidateChronologyInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   Services.ChronologyInput
		want error
	}{
		{"valid, no mapping", Services.ChronologyInput{Title: "History"}, nil},
		{"valid, text description", Services.ChronologyInput{Title: "History", EpisodeDateField: "ep_date", EpisodeDescriptionField: "ep_summary"}, nil},
		{"valid, string description", Services.ChronologyInput{Title: "History", EpisodeDescriptionField: "ep_tagline"}, nil},
		{"blank title", Services.ChronologyInput{Title: "   "}, Services.ErrChronologyTitleLength},
		{"title too long", Services.ChronologyInput{Title: strings.Repeat("я", 256)}, Services.ErrChronologyTitleLength},
		{"date field missing from template", Services.ChronologyInput{Title: "History", EpisodeDateField: "gone"}, Services.ErrChronologyEpisodeDateField},
		{"date field of the wrong type", Services.ChronologyInput{Title: "History", EpisodeDateField: "ep_summary"}, Services.ErrChronologyEpisodeDateField},
		{"description field of the wrong type", Services.ChronologyInput{Title: "History", EpisodeDescriptionField: "ep_count"}, Services.ErrChronologyEpisodeDescField},
		{"description field is the date field", Services.ChronologyInput{Title: "History", EpisodeDescriptionField: "ep_date"}, Services.ErrChronologyEpisodeDescField},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidateChronologyInput(tt.in, chronologyTestTemplate); !errors.Is(got, tt.want) {
				t.Errorf("ValidateChronologyInput() = %v, want %v", got, tt.want)
			}
		})
	}
}

func gregorianDate(year int, month string, day int) map[string]interface{} {
	return map[string]interface{}{
		"format_string": "{month} {day}, {year}",
		"placeholders":  map[string]interface{}{"year": float64(year), "month": month, "day": float64(day)},
	}
}

func TestValidateChronologyEventInput(t *testing.T) {
	t.Parallel()
	episode := int64(7)
	date := gregorianDate(1200, "March", 3)
	emptyDate := map[string]interface{}{"format_string": "{month} {day}, {year}", "placeholders": map[string]interface{}{"year": nil, "month": nil, "day": nil}}
	both := Services.EpisodeEventValues{Date: true, Description: true}
	tests := []struct {
		name        string
		in          Services.ChronologyEventInput
		fromEpisode Services.EpisodeEventValues
		want        error
	}{
		{"manual, complete", Services.ChronologyEventInput{Title: "Battle", Date: date, Description: "It happened"}, Services.EpisodeEventValues{}, nil},
		{"manual, no title", Services.ChronologyEventInput{Title: " ", Date: date, Description: "It happened"}, Services.EpisodeEventValues{}, Services.ErrEventTitleLength},
		{"manual, no date", Services.ChronologyEventInput{Title: "Battle", Description: "It happened"}, Services.EpisodeEventValues{}, Services.ErrEventDateRequired},
		{"manual, date without values", Services.ChronologyEventInput{Title: "Battle", Date: emptyDate, Description: "It happened"}, Services.EpisodeEventValues{}, Services.ErrEventDateRequired},
		{"manual, no description", Services.ChronologyEventInput{Title: "Battle", Date: date}, Services.EpisodeEventValues{}, Services.ErrEventDescriptionRequired},
		{"linked, episode provides both", Services.ChronologyEventInput{EpisodeId: &episode}, both, nil},
		{"linked, no title needed", Services.ChronologyEventInput{EpisodeId: &episode, Date: date, Description: "x"}, Services.EpisodeEventValues{}, nil},
		{"linked, episode gives no date", Services.ChronologyEventInput{EpisodeId: &episode}, Services.EpisodeEventValues{Description: true}, Services.ErrEventDateRequired},
		{"linked, manual date fills the gap", Services.ChronologyEventInput{EpisodeId: &episode, Date: date}, Services.EpisodeEventValues{Description: true}, nil},
		{"linked, episode gives no description", Services.ChronologyEventInput{EpisodeId: &episode}, Services.EpisodeEventValues{Date: true}, Services.ErrEventDescriptionRequired},
		{"linked, overrides the description without one", Services.ChronologyEventInput{EpisodeId: &episode, OverrideDescription: true}, both, Services.ErrEventDescriptionRequired},
		{"linked, overrides the description", Services.ChronologyEventInput{EpisodeId: &episode, OverrideDescription: true, Description: "Mine"}, both, nil},
		{"group, no description needed", Services.ChronologyEventInput{IsEventGroup: true, Title: "The War", Date: date}, Services.EpisodeEventValues{}, nil},
		{"group, no start date", Services.ChronologyEventInput{IsEventGroup: true, Title: "The War"}, Services.EpisodeEventValues{}, Services.ErrEventDateRequired},
		{"group, no title", Services.ChronologyEventInput{IsEventGroup: true, Date: date}, Services.EpisodeEventValues{}, Services.ErrEventTitleLength},
		{"group linked to an episode", Services.ChronologyEventInput{IsEventGroup: true, EpisodeId: &episode}, both, Services.ErrEventGroupEpisode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidateChronologyEventInput(tt.in, tt.fromEpisode); !errors.Is(got, tt.want) {
				t.Errorf("ValidateChronologyEventInput() = %v, want %v", got, tt.want)
			}
		})
	}
}
