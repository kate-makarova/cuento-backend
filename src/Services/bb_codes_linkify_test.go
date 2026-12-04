package Services

import (
	"strings"
	"testing"
)

func TestLinkifyURLs_PostLinks(t *testing.T) {
	t.Parallel()
	const listURL = "http://forum.test/episode-list?order=-name&columns=name,topic_status"
	const listHref = `href="http://forum.test/episode-list?order=-name&amp;columns=name,topic_status"`
	tests := []struct {
		name    string
		bbcode  string
		want    []string
		notWant []string
	}{
		{
			name:    "bare URL keeps its query string",
			bbcode:  "see " + listURL + " here",
			want:    []string{listHref, ">" + strings.ReplaceAll(listURL, "&", "&amp;") + "</a>"},
			notWant: []string{"&amp;amp;"},
		},
		{
			name:    "url tag without value is not linked twice",
			bbcode:  "[url]" + listURL + "[/url]",
			want:    []string{listHref},
			notWant: []string{"&amp;amp;", "<a href=\"http://forum.test/episode-list?order=-name&amp;columns=name,topic_status\"><a"},
		},
		{
			name:    "url tag with a URL as its label is not linked twice",
			bbcode:  "[url=" + listURL + "]" + listURL + "[/url]",
			want:    []string{listHref},
			notWant: []string{"&amp;amp;", "><a "},
		},
		{
			name:   "text after a link is still linkified",
			bbcode: "[url=http://a.test]a[/url] and http://b.test/x?p=1&q=2",
			want:   []string{`href="http://a.test"`, `<a href="http://b.test/x?p=1&amp;q=2">`},
		},
		{
			name:   "trailing punctuation stays outside the link",
			bbcode: "go to http://forum.test/rules.",
			want:   []string{`<a href="http://forum.test/rules">http://forum.test/rules</a>.`},
		},
		{
			name:    "URL in a code block is not linked",
			bbcode:  "[code]http://forum.test/x?a=1&b=2[/code]",
			notWant: []string{"<a "},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := LinkifyURLs(ParseBBCode(tt.bbcode), "", nil)
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("output %q\n  does not contain %q", got, w)
				}
			}
			for _, nw := range tt.notWant {
				if strings.Contains(got, nw) {
					t.Errorf("output %q\n  contains %q", got, nw)
				}
			}
		})
	}
}

func TestOpensOrClosesLink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		tag    string
		inLink bool
		want   bool
	}{
		{"opening a with attributes", `<a href="x">`, false, true},
		{"bare opening a", "<a>", false, true},
		{"uppercase opening a", `<A HREF="x">`, false, true},
		{"closing a", "</a>", true, false},
		{"abbr is not a link", "<abbr>", false, false},
		{"other tag inside a link keeps state", "<b>", true, true},
		{"img outside a link keeps state", `<img src="x">`, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := opensOrClosesLink(tt.tag, tt.inLink); got != tt.want {
				t.Errorf("opensOrClosesLink(%q, %v) = %v, want %v", tt.tag, tt.inLink, got, tt.want)
			}
		})
	}
}
