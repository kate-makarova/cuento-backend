package Services

import (
	"cuento-backend/src/Entities"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func nextPowerOf10(n int64) int64 {
	p := int64(1)
	for p < n {
		p *= 10
	}
	return p
}

// computeFreeFormatDateSort fetches the free_format_date template and computes
// a sortable integer. Each placeholder occupies a fixed power-of-10 "slot" wide enough
// to hold all its possible values, so the most-significant position always dominates.
func computeFreeFormatDateSort(freeFormatDateId *int, placeholders map[string]interface{}, db DBExecutor) int64 {
	if freeFormatDateId == nil || len(placeholders) == 0 {
		return 0
	}

	var ffdJSON string
	err := db.QueryRow(`SELECT free_format_date FROM free_format_date_settings WHERE id = ?`, *freeFormatDateId).Scan(&ffdJSON)
	if err != nil || ffdJSON == "" {
		return 0
	}

	var template Entities.FreeFormatDate
	if err := json.Unmarshal([]byte(ffdJSON), &template); err != nil {
		return 0
	}

	sorted := make([]Entities.FreeFormatDatePlaceholder, len(template.Placeholders))
	copy(sorted, template.Placeholders)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Position < sorted[j].Position
	})

	// Compute the cardinality of each placeholder, then round up to the next power of 10
	// so each position occupies a clean digit group in the final integer.
	slotSizes := make([]int64, len(sorted))
	for i, p := range sorted {
		var cardinality int64
		if p.Type == Entities.FreeFormatDatePlaceholderTypeList {
			cardinality = int64(len(p.ValueList))
		} else {
			min := 0
			if p.MinValue != nil {
				min = *p.MinValue
			}
			max := min + 999
			if p.MaxValue != nil {
				max = *p.MaxValue
			}
			cardinality = int64(max-min) + 1
		}
		slotSizes[i] = nextPowerOf10(cardinality)
	}

	var sortValue int64
	for i, p := range sorted {
		var val int64
		raw := placeholders[p.Name]
		if p.Type == Entities.FreeFormatDatePlaceholderTypeList {
			if s, ok := raw.(string); ok {
				for idx, v := range p.ValueList {
					if v == s {
						val = int64(idx) + 1
						break
					}
				}
			}
		} else if p.IsHiddenNegative {
			// User inputs positive values [min,max] but sorting treats the range as [-max,-min].
			// Mapping: input v → normalized = v - min (null → max, placing it after all valid values).
			max := int64(0)
			if p.MaxValue != nil {
				max = int64(*p.MaxValue)
			}
			min := int64(0)
			if p.MinValue != nil {
				min = int64(*p.MinValue)
			}
			if f, ok := raw.(float64); ok {
				val = int64(f) - min
			} else if raw == nil {
				val = max
			}
		} else {
			min := int64(0)
			if p.MinValue != nil {
				min = int64(*p.MinValue)
			}
			if f, ok := raw.(float64); ok {
				if min < 0 {
					val = int64(f) - min
				} else {
					val = int64(f)
				}
			} else if raw == nil && min < 0 {
				val = -min
			}
		}
		// Weight = product of slot sizes for all less-significant positions
		weight := int64(1)
		for j := i + 1; j < len(slotSizes); j++ {
			weight *= slotSizes[j]
		}
		sortValue += val * weight
	}

	return sortValue
}

// buildFreeFormatDateStoredValue converts the incoming {faction_id, format_string, placeholders}
// payload into a FreeFormatDateFieldValue and computes its sort value.
func buildFreeFormatDateStoredValue(raw map[string]interface{}, entityId int64, entityType string, db DBExecutor) (jsonStr string, sortVal int64, err error) {
	formatString, _ := raw["format_string"].(string)

	placeholders, _ := raw["placeholders"].(map[string]interface{})

	var freeFormatDateId *int
	if fid := raw["free_format_date_id"]; fid != nil {
		if f, ok := fid.(float64); ok {
			i := int(f)
			freeFormatDateId = &i
		}
	}

	sortVal = computeFreeFormatDateSort(freeFormatDateId, placeholders, db)

	formattedString := renderFreeFormatDate(formatString, placeholders)

	isCustom, _ := raw["is_custom"].(bool)

	stored := Entities.FreeFormatDateFieldValue{
		EntityId:         int(entityId),
		EntityType:       entityType,
		FreeFormatDateId: freeFormatDateId,
		FormatString:     formatString,
		FormattedString:  formattedString,
		Placeholders:     placeholders,
		SortValue:        sortVal,
		IsCustom:         isCustom,
	}

	jsonBytes, err := json.Marshal(stored)
	if err != nil {
		return "", 0, err
	}
	return string(jsonBytes), sortVal, nil
}

// renderFreeFormatDate fills the {name} placeholders of a format string with their values.
func renderFreeFormatDate(format string, placeholders map[string]interface{}) string {
	rendered := format
	for k, v := range placeholders {
		rendered = strings.ReplaceAll(rendered, "{"+k+"}", fmt.Sprintf("%v", v))
	}
	return rendered
}

// FreeFormatDateText returns the display text of a stored free-format date value: its
// formatted_string, or the format string filled in when that is missing. The bool is false
// when the value has neither.
func FreeFormatDateText(value map[string]interface{}) (string, bool) {
	if fs, ok := value["formatted_string"].(string); ok && fs != "" {
		return fs, true
	}
	format, ok := value["format_string"].(string)
	if !ok {
		return "", false
	}
	placeholders, _ := value["placeholders"].(map[string]interface{})
	return renderFreeFormatDate(format, placeholders), true
}
