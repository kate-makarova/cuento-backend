package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestValidatePlaylistName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  error
	}{
		{"ordinary name", "Battle themes", nil},
		{"empty", "", Services.ErrPlaylistNameLength},
		{"only spaces", "   ", Services.ErrPlaylistNameLength},
		{"255 characters", strings.Repeat("я", 255), nil},
		{"256 characters", strings.Repeat("я", 256), Services.ErrPlaylistNameLength},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidatePlaylistName(tt.input); !errors.Is(got, tt.want) {
				t.Errorf("ValidatePlaylistName(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestValidatePlaylistEntry(t *testing.T) {
	t.Parallel()
	type in = Services.PlaylistEntryInput
	tests := []struct {
		name  string
		input in
		want  error
	}{
		{"https mp3", in{Url: "https://example.com/music/theme.mp3"}, nil},
		{"http mp3 with title", in{Title: "Theme", Url: "http://example.com/theme.mp3"}, nil},
		{"upper-case extension", in{Url: "https://example.com/THEME.MP3"}, nil},
		{"query string after the extension", in{Url: "https://example.com/theme.mp3?dl=1"}, nil},
		{"surrounding spaces", in{Url: "  https://example.com/theme.mp3  "}, nil},
		{"other audio formats like in posts", in{Url: "https://example.com/theme.ogg"}, nil},
		{"soundcloud", in{Url: "https://soundcloud.com/artist/track", SourceSite: "soundcloud"}, nil},
		{"soundcloud in capitals", in{Url: "https://soundcloud.com/artist/track", SourceSite: "SoundCloud"}, nil},
		{"spotify", in{Url: "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC", SourceSite: "spotify"}, nil},
		{"archive.org", in{Url: "https://archive.org/details/some-item", SourceSite: "archive"}, nil},
		{"bandcamp", in{Url: "https://bandcamp.com/EmbeddedPlayer/album=1/size=large", SourceSite: "bandcamp"}, nil},
		{"empty link", in{Url: ""}, Services.ErrPlaylistEntryURL},
		{"not an audio file", in{Url: "https://example.com/theme.txt"}, Services.ErrPlaylistEntryURL},
		{"extension at the end of the query, as posts allow", in{Url: "https://example.com/play?f=theme.mp3"}, nil},
		{"extension in the middle of the query", in{Url: "https://example.com/play?f=theme.mp3&x=1"}, Services.ErrPlaylistEntryURL},
		{"soundcloud link as a direct file", in{Url: "https://soundcloud.com/artist/track"}, Services.ErrPlaylistEntryURL},
		{"another site as soundcloud", in{Url: "https://example.com/theme.mp3", SourceSite: "soundcloud"}, Services.ErrPlaylistEntryURL},
		{"unknown service", in{Url: "https://example.com/theme.mp3", SourceSite: "napster"}, Services.ErrPlaylistEntryURL},
		{"javascript scheme", in{Url: "javascript:alert(1)//.mp3"}, Services.ErrPlaylistEntryURL},
		{"ftp scheme", in{Url: "ftp://example.com/theme.mp3"}, Services.ErrPlaylistEntryURL},
		{"relative path", in{Url: "/files/theme.mp3"}, Services.ErrPlaylistEntryURL},
		{"bbcode in the link", in{Url: "https://example.com/a[/audio][b]x[/b].mp3"}, Services.ErrPlaylistEntryURL},
		{"bbcode in the service", in{Url: "https://soundcloud.com/a/b", SourceSite: "soundcloud]"}, Services.ErrPlaylistEntryURL},
		{"too long", in{Url: "https://example.com/" + strings.Repeat("a", 2030) + ".mp3"}, Services.ErrPlaylistEntryURL},
		{"title too long", in{Title: strings.Repeat("t", 256), Url: "https://example.com/a.mp3"}, Services.ErrPlaylistEntryTitle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.ValidatePlaylistEntry(tt.input); !errors.Is(got, tt.want) {
				t.Errorf("ValidatePlaylistEntry(%+v) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestValidatePlaylistRows(t *testing.T) {
	t.Parallel()
	type in = Services.PlaylistEntryInput
	tests := []struct {
		name    string
		source  string
		rows    []in
		wantRow int // 0: no row error
		want    error
	}{
		{"several links of the batch source", "soundcloud", []in{{Url: "https://soundcloud.com/a/1"}, {Title: "Two", Url: "https://soundcloud.com/a/2"}}, 0, nil},
		{"the batch source overrides a row's own", "", []in{{Url: "https://soundcloud.com/a/1", SourceSite: "soundcloud"}}, 1, Services.ErrPlaylistEntryURL},
		{"bad link names its row", "spotify", []in{{Url: "https://open.spotify.com/track/a"}, {Url: "https://open.spotify.com/track/b"}, {Url: "https://example.com/c.mp3"}}, 3, Services.ErrPlaylistEntryURL},
		{"long title names its row", "", []in{{Title: strings.Repeat("t", 256), Url: "https://example.com/a.mp3"}}, 1, Services.ErrPlaylistEntryTitle},
		{"no rows", "", nil, 0, Services.ErrPlaylistNoEntries},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := Services.ValidatePlaylistRows(tt.source, tt.rows)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ValidatePlaylistRows = %v, want %v", err, tt.want)
			}
			var rowErr *Services.PlaylistRowError
			gotRow := 0
			if errors.As(err, &rowErr) {
				gotRow = rowErr.Row
			}
			if gotRow != tt.wantRow {
				t.Errorf("row %d, want %d", gotRow, tt.wantRow)
			}
		})
	}
}

// RenderAudioPlayer must give exactly what a post shows for the same [audio] tag.
func TestRenderAudioPlayer_MatchesPosts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, sourceSite, url string
		contains              []string
	}{
		{"direct file", "", "https://example.com/a.mp3", []string{"<audio ", `src="https://example.com/a.mp3"`, `controls="true"`}},
		{"direct file with query parameters", "", "https://example.com/a.mp3?dl=1&v=2", []string{`src="https://example.com/a.mp3?dl=1&amp;v=2"`}},
		{"soundcloud", "soundcloud", "https://soundcloud.com/artist/track", []string{"<iframe ", `src="https://w.soundcloud.com/player/?url=https%3A%2F%2Fsoundcloud.com%2Fartist%2Ftrack"`, `height="166"`}},
		{"spotify", "spotify", "https://open.spotify.com/track/abc123", []string{"<iframe ", `src="https://open.spotify.com/embed/track/abc123"`}},
		{"archive.org", "archive", "https://archive.org/details/item1", []string{"<iframe ", `src="https://archive.org/embed/item1"`, `height="60"`}},
		{"bandcamp", "bandcamp", "https://bandcamp.com/EmbeddedPlayer/album=1", []string{"<iframe ", `src="https://bandcamp.com/EmbeddedPlayer/album=1"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Services.RenderAudioPlayer(tt.sourceSite, tt.url)
			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("RenderAudioPlayer(%q, %q) = %s, missing %s", tt.sourceSite, tt.url, got, want)
				}
			}
			post := Services.ParseBBCode(Services.AudioBBCode(tt.sourceSite, tt.url))
			if !sameTagIgnoringAttrOrder(got, post) {
				t.Errorf("playlist player %s differs from the post rendering %s", got, post)
			}
		})
	}
}

// Post [audio] rendering is unchanged by moving the logic into audioPlayerTag.
func TestParseBBCode_Audio(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, input string
		contains    []string
	}{
		{"direct file", "[audio]https://example.com/a.ogg[/audio]", []string{"<audio ", `src="https://example.com/a.ogg"`, `preload="metadata"`}},
		{"service", "[audio source_site=soundcloud]https://soundcloud.com/a/b[/audio]", []string{"<iframe ", "w.soundcloud.com/player"}},
		{"quoted service", `[audio source_site="spotify"]https://open.spotify.com/album/xyz[/audio]`, []string{"open.spotify.com/embed/album/xyz"}},
		{"ampersand in a direct link is escaped once", "[audio]https://example.com/a.mp3?x=1&y=2[/audio]", []string{`src="https://example.com/a.mp3?x=1&amp;y=2"`}},
		{"quote in a link cannot leave the attribute", `[audio]https://example.com/a"onerror="alert(1).mp3[/audio]`, []string{`src="https://example.com/a&#34;onerror=&#34;alert(1).mp3"`}},
		{"not an audio file", "[audio]https://example.com/a.txt[/audio]", nil},
		{"link of another site", "[audio source_site=soundcloud]https://example.com/a.mp3[/audio]", nil},
		{"unknown service", "[audio source_site=napster]https://example.com/a.mp3[/audio]", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := Services.ParseBBCode(tt.input)
			if tt.contains == nil && (strings.Contains(got, "<audio") || strings.Contains(got, "<iframe")) {
				t.Errorf("expected no player, got %s", got)
			}
			for _, want := range tt.contains {
				if !strings.Contains(got, want) {
					t.Errorf("ParseBBCode(%q) = %s, missing %s", tt.input, got, want)
				}
			}
		})
	}
}

// sameTagIgnoringAttrOrder compares two single-element HTML snippets whose attributes may come
// in any order (the bbcode library writes them from a map).
func sameTagIgnoringAttrOrder(a, b string) bool {
	attrs := func(s string) []string {
		parts := attrRe.FindAllString(s, -1)
		sort.Strings(parts)
		return parts
	}
	strip := func(s string) string { return attrRe.ReplaceAllString(s, "") }
	return strip(a) == strip(b) && strings.Join(attrs(a), " ") == strings.Join(attrs(b), " ")
}

var attrRe = regexp.MustCompile(` [a-z-]+="[^"]*"`)

func TestAssociationStatusFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		attacher, owner int
		isPlayer        bool
		want            string
	}{
		{"owner attaches", 5, 5, false, Entities.AssociationApproved},
		{"episode player attaches", 7, 5, true, Entities.AssociationApproved},
		{"someone else proposes", 7, 5, false, Entities.AssociationPending},
		{"target without owner", 7, 0, false, Entities.AssociationPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Services.AssociationStatusFor(tt.attacher, tt.owner, tt.isPlayer); got != tt.want {
				t.Errorf("AssociationStatusFor(%d, %d, %v) = %q, want %q", tt.attacher, tt.owner, tt.isPlayer, got, tt.want)
			}
		})
	}
}

func TestPlaylistEditRights_CanEdit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		rights Services.PlaylistEditRights
		owner  int
		want   bool
	}{
		{"guest", Services.PlaylistEditRights{UserID: 0, EditOwn: true, EditOthers: true}, 0, false},
		{"owner with edit_own", Services.PlaylistEditRights{UserID: 3, EditOwn: true}, 3, true},
		{"owner without edit_own", Services.PlaylistEditRights{UserID: 3, EditOthers: true}, 3, false},
		{"other user without edit_others", Services.PlaylistEditRights{UserID: 4, EditOwn: true}, 3, false},
		{"other user with edit_others", Services.PlaylistEditRights{UserID: 4, EditOthers: true}, 3, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.rights.CanEdit(tt.owner); got != tt.want {
				t.Errorf("CanEdit(%d) with %+v = %v, want %v", tt.owner, tt.rights, got, tt.want)
			}
		})
	}
}

func TestTypedNotification_Playlist(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"playlist_proposal", "playlist_added"} {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			got := Entities.TypedNotification(Entities.NotificationBase{Id: 1, Type: typ},
				[]byte(`{"playlist_id": 4, "entity_type": "episode", "entity_id": 9, "topic_id": 12}`))
			n, ok := got.(*Entities.PlaylistNotification)
			if !ok {
				t.Fatalf("expected *PlaylistNotification, got %T", got)
			}
			if n.Data.PlaylistId != 4 || n.Data.EntityType != "episode" || n.Data.EntityId != 9 || n.Data.TopicId == nil || *n.Data.TopicId != 12 {
				t.Errorf("unexpected data %+v", n.Data)
			}
		})
	}
}
