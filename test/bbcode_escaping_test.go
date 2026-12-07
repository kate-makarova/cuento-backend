package test

import (
	"cuento-backend/src/Services"
	"strings"
	"testing"
)

// Attribute values must be escaped exactly once: the bbcode library escapes them when writing
// the HTML, so escaping them before as well shows "&amp;" to readers and breaks links and CSS.
func TestParseBBCode_AttributesEscapedOnce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, input string
		want        string
		notWant     string
	}{
		{"spoiler title with an ampersand", "[spoiler=Tom & Jerry]x[/spoiler]", `data-title="Tom &amp; Jerry"`, "&amp;amp;"},
		{"spoiler title with markup stays text", "[spoiler=a<b>c]x[/spoiler]", `data-title="a&lt;b&gt;c"`, "<b>"},
		{"div style with a quoted font", "[div style=\"font-family: 'Times New Roman'\"]x[/div]", `style="font-family: &#39;Times New Roman&#39;"`, "&amp;#39;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Services.ParseBBCode(tt.input)
			if !strings.Contains(got, tt.want) {
				t.Errorf("ParseBBCode(%q) = %s, missing %s", tt.input, got, tt.want)
			}
			if strings.Contains(got, tt.notWant) {
				t.Errorf("ParseBBCode(%q) = %s, must not contain %s", tt.input, got, tt.notWant)
			}
		})
	}
}
