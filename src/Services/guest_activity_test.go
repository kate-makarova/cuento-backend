package Services

import "testing"

func TestGuestActivityStorage_StoresBotInfo(t *testing.T) {
	t.Parallel()
	s := NewGuestActivityStorage()
	s.UpdateLocation("fingerprint-human", "index", "", BotInfo{})
	s.UpdateLocation("fingerprint-google", "topic", "5", BotInfo{IsBot: true, Name: "Google"})

	byPage := map[string]GuestEntry{}
	for _, g := range s.GetActiveGuests() {
		byPage[g.CurrentPageType] = g
	}
	if got := byPage["index"].Bot; got != (BotInfo{}) {
		t.Errorf("human guest bot = %+v, want none", got)
	}
	if got := byPage["topic"].Bot; got != (BotInfo{IsBot: true, Name: "Google"}) {
		t.Errorf("bot guest bot = %+v, want Google", got)
	}

	s.UpdateLocation("fingerprint-google", "index", "", BotInfo{IsBot: true, Name: "Bing"})
	for _, g := range s.GetActiveGuests() {
		if g.Bot.IsBot && g.Bot.Name != "Bing" {
			t.Errorf("bot name after update = %q, want Bing", g.Bot.Name)
		}
	}
}

func TestGuestActivityStorage_Counts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		bots       []BotInfo
		wantGuests int
		wantBots   int
	}{
		{"empty", nil, 0, 0},
		{"only humans", []BotInfo{{}, {}}, 2, 0},
		{"only bots", []BotInfo{{IsBot: true, Name: "Google"}, {IsBot: true}}, 0, 2},
		{"mixed", []BotInfo{{}, {}, {IsBot: true, Name: "Google"}, {IsBot: true, Name: "Bing"}, {IsBot: true}}, 2, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewGuestActivityStorage()
			for i, b := range tt.bots {
				s.UpdateLocation(string(rune('a'+i)), "index", "", b)
			}
			guests, bots := s.Counts()
			if guests != tt.wantGuests || bots != tt.wantBots {
				t.Errorf("Counts() = (%d, %d), want (%d, %d)", guests, bots, tt.wantGuests, tt.wantBots)
			}
		})
	}
}
