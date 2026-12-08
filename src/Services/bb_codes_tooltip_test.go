package Services

import "testing"

func TestParseBBCode_Tooltip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			"content and description",
			"[tooltip][content]NASA[/content][description]Space agency[/description][/tooltip]",
			`<tooltip-box>NASA<tooltip-text hidden="">Space agency</tooltip-text></tooltip-box>`,
		},
		{
			"parts in any order",
			"[tooltip][description]Space agency[/description][content]NASA[/content][/tooltip]",
			`<tooltip-box>NASA<tooltip-text hidden="">Space agency</tooltip-text></tooltip-box>`,
		},
		{
			"b, i and u in description",
			"[tooltip][content]x[/content][description][b]bold[/b] [i]it[/i] [u]un[/u][/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden=""><b>bold</b> <i>it</i> <u>un</u></tooltip-text></tooltip-box>`,
		},
		{
			"line breaks in description become br",
			"[tooltip][content]x[/content][description]one\ntwo[/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden="">one<br>two</tooltip-text></tooltip-box>`,
		},
		{
			"multi-line layout leaves no stray breaks",
			"[tooltip]\n[content]\nNASA\n[/content]\n[description]\none\ntwo\n[/description]\n[/tooltip]",
			`<tooltip-box>NASA<tooltip-text hidden="">one<br>two</tooltip-text></tooltip-box>`,
		},
		{
			"other tags in description stay literal",
			"[tooltip][content]x[/content][description][url=http://a.b]link[/url] [img]http://a.b/c.png[/img][/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden="">[url=http://a.b]link[/url] [img]http://a.b/c.png[/img]</tooltip-text></tooltip-box>`,
		},
		{
			"allowed tags inside a literal tag still render",
			"[tooltip][content]x[/content][description][color=red][b]hot[/b][/color][/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden="">[color=red]<b>hot</b>[/color]</tooltip-text></tooltip-box>`,
		},
		{
			"nested tooltip in description stays literal",
			"[tooltip][content]x[/content][description][tooltip]y[/tooltip][/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden="">[tooltip]y[/tooltip]</tooltip-text></tooltip-box>`,
		},
		{
			"content renders any tag",
			"[tooltip][content][color=red]x[/color] [url]http://a.b[/url][/content][description]d[/description][/tooltip]",
			`<tooltip-box><span style="color: red;">x</span> <a href="http://a.b">http://a.b</a><tooltip-text hidden="">d</tooltip-text></tooltip-box>`,
		},
		{
			"text outside parts is dropped",
			"[tooltip]stray[content]x[/content] more [description]d[/description][/tooltip]",
			`<tooltip-box>x<tooltip-text hidden="">d</tooltip-text></tooltip-box>`,
		},
		{
			"no description renders content only",
			"[tooltip][content][b]x[/b][/content][/tooltip]",
			`<b>x</b>`,
		},
		{
			"blank description renders content only",
			"[tooltip][content]x[/content][description] \n [/description][/tooltip]",
			`x`,
		},
		{
			"no content renders nothing",
			"a[tooltip][description]d[/description][/tooltip]b",
			`ab`,
		},
		{
			"parts outside a tooltip stay literal",
			"[content]x[/content] [description]y[/description]",
			`[content]x[/content] [description]y[/description]`,
		},
		{
			"cyrillic text",
			"[tooltip][content]НАСА[/content][description]Космическое агентство[/description][/tooltip]",
			`<tooltip-box>НАСА<tooltip-text hidden="">Космическое агентство</tooltip-text></tooltip-box>`,
		},
		{
			"html is escaped in both parts",
			`[tooltip][content]<script>x</script>[/content][description]"><img src=x onerror=alert(1)>[/description][/tooltip]`,
			`<tooltip-box>&lt;script&gt;x&lt;/script&gt;<tooltip-text hidden="">&#34;&gt;&lt;img src=x onerror=alert(1)&gt;</tooltip-text></tooltip-box>`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ParseBBCode(tt.input); got != tt.expected {
				t.Errorf("ParseBBCode(%q)\n got: %s\nwant: %s", tt.input, got, tt.expected)
			}
		})
	}
}
