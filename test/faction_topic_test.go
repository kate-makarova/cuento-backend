package test

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Services"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type factionTopicFixture struct {
	*fixture
	faction int
}

func newFactionTopicFixture(t *testing.T) *factionTopicFixture {
	t.Helper()
	f := &factionTopicFixture{fixture: newFixture(t)}
	f.faction = f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('House', 0, true, 0)")
	return f
}

func (f *factionTopicFixture) link(t *testing.T, topicID int) {
	t.Helper()
	f.exec(t, "INSERT INTO faction_topics (faction_id, topic_id) VALUES (?, ?)", f.faction, topicID)
}

func (f *factionTopicFixture) linkCount(t *testing.T) int {
	t.Helper()
	return f.count(t, "SELECT COUNT(*) FROM faction_topics WHERE faction_id = ?", f.faction)
}

type factionTopicPage struct {
	Topics  []Entities.FactionTopic `json:"topics"`
	HasMore bool                    `json:"has_more"`
}

func topicNames(items []Entities.FactionTopic) string {
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Name
	}
	return strings.Join(names, ",")
}

func TestLinkFactionTopic_Access(t *testing.T) {
	tests := []struct {
		name     string
		user     func(f *factionTopicFixture) int
		subforum func(f *factionTopicFixture) int
		want     int
	}{
		{"unauthenticated", func(f *factionTopicFixture) int { return 0 }, func(f *factionTopicFixture) int { return f.subA }, http.StatusUnauthorized},
		{"user without a role", func(f *factionTopicFixture) int { return f.noRole }, func(f *factionTopicFixture) int { return f.subA }, http.StatusForbidden},
		{"subforum read but insufficient role", func(f *factionTopicFixture) int { return f.guestUser }, func(f *factionTopicFixture) int { return f.subA }, http.StatusForbidden},
		{"role and subforum read but no faction edit", func(f *factionTopicFixture) int { return f.member }, func(f *factionTopicFixture) int { return f.subA }, http.StatusForbidden},
		{"faction edit but no subforum read", func(f *factionTopicFixture) int {
			f.grantEntity(t, "user", f.member, Services.EntityFaction, Services.ActionEdit, "one", f.faction)
			return f.member
		}, func(f *factionTopicFixture) int { return f.subB }, http.StatusForbidden},
		{"faction edit, read only on another subforum", func(f *factionTopicFixture) int {
			f.grantEntity(t, "user", f.member, Services.EntityFaction, Services.ActionEdit, "one", f.faction)
			f.exec(t, "DELETE FROM role_permission WHERE role_id = ? AND permission = ?", roleUser, fmt.Sprintf("subforum_read:%d", f.subPrivate))
			return f.member
		}, func(f *factionTopicFixture) int { return f.subPrivate }, http.StatusForbidden},
		{"faction edit and subforum read", func(f *factionTopicFixture) int {
			f.grantEntity(t, "user", f.member, Services.EntityFaction, Services.ActionEdit, "one", f.faction)
			return f.member
		}, func(f *factionTopicFixture) int { return f.subA }, http.StatusOK},
		{"admin", func(f *factionTopicFixture) int { return f.admin }, func(f *factionTopicFixture) int { return f.subB }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFactionTopicFixture(t)
			topic := f.addTopic(t, tt.subforum(f), f.admin, Entities.GeneralTopic, "Rules")
			w := f.do(t, "POST", fmt.Sprintf("/faction/%d/topics/add", f.faction), tt.user(f), map[string]interface{}{"topic_id": topic})
			expectStatus(t, w, tt.want)
			wantLinks := 0
			if tt.want == http.StatusOK {
				wantLinks = 1
			}
			if got := f.linkCount(t); got != wantLinks {
				t.Errorf("links = %d, want %d", got, wantLinks)
			}
		})
	}
}

func TestFactionTopicEditEndpoints_Access(t *testing.T) {
	endpoints := map[string]func(f *factionTopicFixture, topic int) (string, string){
		"candidates": func(f *factionTopicFixture, _ int) (string, string) {
			return "GET", fmt.Sprintf("/faction/%d/topic-candidates/Rul", f.faction)
		},
		"unlink": func(f *factionTopicFixture, topic int) (string, string) {
			return "POST", fmt.Sprintf("/faction/%d/topics/delete/%d", f.faction, topic)
		},
	}
	users := []struct {
		name string
		user func(f *factionTopicFixture) int
		want int
	}{
		{"unauthenticated", func(f *factionTopicFixture) int { return 0 }, http.StatusUnauthorized},
		{"user without a role", func(f *factionTopicFixture) int { return f.noRole }, http.StatusForbidden},
		{"member without faction edit", func(f *factionTopicFixture) int { return f.member }, http.StatusForbidden},
		{"faction edit on another faction", func(f *factionTopicFixture) int {
			other := f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Other', 0, true, 0)")
			f.grantEntity(t, "user", f.member, Services.EntityFaction, Services.ActionEdit, "one", other)
			return f.member
		}, http.StatusForbidden},
		{"member with faction edit", func(f *factionTopicFixture) int {
			f.grantEntity(t, "user", f.member, Services.EntityFaction, Services.ActionEdit, "one", f.faction)
			return f.member
		}, http.StatusOK},
		{"admin", func(f *factionTopicFixture) int { return f.admin }, http.StatusOK},
	}
	for endpoint, build := range endpoints {
		for _, u := range users {
			t.Run(endpoint+"/"+u.name, func(t *testing.T) {
				f := newFactionTopicFixture(t)
				topic := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Rules")
				f.link(t, topic)
				method, path := build(f, topic)
				expectStatus(t, f.do(t, method, path, u.user(f), nil), u.want)
			})
		}
	}
}

func TestLinkFactionTopic_Validation(t *testing.T) {
	tests := []struct {
		name  string
		topic func(f *factionTopicFixture) int
		want  int
	}{
		{"lore topic", func(f *factionTopicFixture) int { return f.addTopic(t, f.subA, f.admin, Entities.LoreTopic, "History") }, http.StatusOK},
		{"scene topic", func(f *factionTopicFixture) int { return f.addTopic(t, f.subA, f.admin, Entities.EpisodeTopic, "Scene") }, http.StatusBadRequest},
		{"character sheet topic", func(f *factionTopicFixture) int {
			_, topic := f.addCharacter(t, f.subA, f.member, "Hero")
			return topic
		}, http.StatusBadRequest},
		{"deleted topic", func(f *factionTopicFixture) int {
			topic := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Gone")
			f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, topic)
			return topic
		}, http.StatusNotFound},
		{"unknown topic", func(f *factionTopicFixture) int { return 99999 }, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFactionTopicFixture(t)
			w := f.do(t, "POST", fmt.Sprintf("/faction/%d/topics/add", f.faction), f.admin, map[string]interface{}{"topic_id": tt.topic(f)})
			expectStatus(t, w, tt.want)
		})
	}

	t.Run("unknown faction", func(t *testing.T) {
		f := newFactionTopicFixture(t)
		topic := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Rules")
		expectStatus(t, f.do(t, "POST", "/faction/99999/topics/add", f.admin, map[string]interface{}{"topic_id": topic}), http.StatusNotFound)
	})
	t.Run("missing topic_id", func(t *testing.T) {
		f := newFactionTopicFixture(t)
		expectStatus(t, f.do(t, "POST", fmt.Sprintf("/faction/%d/topics/add", f.faction), f.admin, map[string]interface{}{}), http.StatusBadRequest)
	})
}

func TestLinkAndUnlinkFactionTopic_Idempotent(t *testing.T) {
	f := newFactionTopicFixture(t)
	topic := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Rules")
	addPath := fmt.Sprintf("/faction/%d/topics/add", f.faction)
	for i := 0; i < 2; i++ {
		expectStatus(t, f.do(t, "POST", addPath, f.admin, map[string]interface{}{"topic_id": topic}), http.StatusOK)
	}
	if got := f.linkCount(t); got != 1 {
		t.Errorf("links after adding twice = %d, want 1", got)
	}
	deletePath := fmt.Sprintf("/faction/%d/topics/delete/%d", f.faction, topic)
	for i := 0; i < 2; i++ {
		expectStatus(t, f.do(t, "POST", deletePath, f.admin, nil), http.StatusOK)
	}
	if got := f.linkCount(t); got != 0 {
		t.Errorf("links after removing twice = %d, want 0", got)
	}
}

func TestListFactionTopics_Visibility(t *testing.T) {
	f := newFactionTopicFixture(t)
	f.link(t, f.addTopic(t, f.subA, f.admin, Entities.LoreTopic, "B open lore"))
	f.link(t, f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "A open general"))
	f.link(t, f.addTopic(t, f.subB, f.admin, Entities.GeneralTopic, "C admins only"))
	deleted := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "D deleted")
	f.link(t, deleted)
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deleted)
	f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "E not linked")

	tests := []struct {
		name string
		user int
		want string
	}{
		{"guest", 0, "A open general,B open lore"},
		{"member", f.member, "A open general,B open lore"},
		{"admin", f.admin, "A open general,B open lore,C admins only"},
		{"user without a role reads as a guest", f.noRole, "A open general,B open lore"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := f.do(t, "GET", fmt.Sprintf("/faction/%d/topics", f.faction), tt.user, nil)
			expectStatus(t, w, http.StatusOK)
			var res factionTopicPage
			decodeBody(t, w, &res)
			if got := topicNames(res.Topics); got != tt.want || res.HasMore {
				t.Errorf("topics = %q (has_more %v), want %q", got, res.HasMore, tt.want)
			}
		})
	}

	t.Run("item fields", func(t *testing.T) {
		w := f.do(t, "GET", fmt.Sprintf("/faction/%d/topics", f.faction), 0, nil)
		var res factionTopicPage
		decodeBody(t, w, &res)
		lore := res.Topics[1]
		if lore.Type != Entities.LoreTopic || lore.SubforumId != f.subA || lore.SubforumName != "Subforum A" {
			t.Errorf("lore topic = %+v, want type lore in Subforum A", lore)
		}
	})
}

func TestListFactionTopics_HiddenFaction(t *testing.T) {
	f := newFactionTopicFixture(t)
	f.exec(t, "UPDATE factions SET faction_status = ? WHERE id = ?", Entities.FactionPending, f.faction)
	tests := []struct {
		name    string
		faction int
		user    int
		want    int
	}{
		{"pending faction, guest", f.faction, 0, http.StatusNotFound},
		{"pending faction, member", f.faction, f.member, http.StatusNotFound},
		{"pending faction, admin", f.faction, f.admin, http.StatusOK},
		{"unknown faction", 99999, f.admin, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectStatus(t, f.do(t, "GET", fmt.Sprintf("/faction/%d/topics", tt.faction), tt.user, nil), tt.want)
		})
	}
}

func TestListFactionTopics_Paging(t *testing.T) {
	f := newFactionTopicFixture(t)
	for i := 0; i < 51; i++ {
		f.link(t, f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, fmt.Sprintf("Topic %02d", i)))
	}
	first, hasMore, err := Services.ListFactionTopics(f.faction, f.member, 1, f.db)
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(first) != 50 || !hasMore || first[0].Name != "Topic 00" {
		t.Errorf("page 1 = %d topics starting %q, has_more %v; want 50 from Topic 00 and more", len(first), first[0].Name, hasMore)
	}
	second, hasMore, err := Services.ListFactionTopics(f.faction, f.member, 2, f.db)
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if topicNames(second) != "Topic 50" || hasMore {
		t.Errorf("page 2 = %q, has_more %v; want only Topic 50", topicNames(second), hasMore)
	}
}

func TestSearchFactionTopicCandidates(t *testing.T) {
	f := newFactionTopicFixture(t)
	f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Lion rules")
	f.addTopic(t, f.subA, f.admin, Entities.LoreTopic, "Lion history")
	f.addTopic(t, f.subA, f.admin, Entities.EpisodeTopic, "Lion scene")
	f.addTopic(t, f.subB, f.admin, Entities.GeneralTopic, "Lion council")
	f.link(t, f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Lion linked"))
	deleted := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Lion deleted")
	f.exec(t, "UPDATE topics SET status = ? WHERE id = ?", Entities.DeletedTopic, deleted)
	f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Wolf rules")

	tests := []struct {
		name string
		user int
		term string
		want string
	}{
		{"member sees readable general and lore", f.member, "Lion", "Lion history,Lion rules"},
		{"admin also sees other subforum", f.admin, "Lion", "Lion council,Lion history,Lion rules"},
		{"blank term", f.admin, "   ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Services.SearchFactionTopicCandidates(f.faction, tt.user, tt.term, f.db)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			if names := topicNames(got); names != tt.want {
				t.Errorf("candidates = %q, want %q", names, tt.want)
			}
		})
	}

	t.Run("through the endpoint", func(t *testing.T) {
		w := f.do(t, "GET", fmt.Sprintf("/faction/%d/topic-candidates/Wolf", f.faction), f.admin, nil)
		expectStatus(t, w, http.StatusOK)
		var res []Entities.FactionTopic
		decodeBody(t, w, &res)
		if topicNames(res) != "Wolf rules" {
			t.Errorf("candidates = %q, want Wolf rules", topicNames(res))
		}
	})
}

func TestFactionTopics_CascadeOnDelete(t *testing.T) {
	f := newFactionTopicFixture(t)
	topic := f.addTopic(t, f.subA, f.admin, Entities.GeneralTopic, "Rules")
	f.link(t, topic)
	expectStatus(t, f.do(t, "GET", fmt.Sprintf("/faction/delete/%d", f.faction), f.admin, nil), http.StatusOK)
	if got := f.count(t, "SELECT COUNT(*) FROM faction_topics WHERE topic_id = ?", topic); got != 0 {
		t.Errorf("links after deleting the faction = %d, want 0", got)
	}

	f.faction = f.insert(t, "INSERT INTO factions (name, level, show_on_profile, faction_status) VALUES ('Second', 0, true, 0)")
	f.link(t, topic)
	f.exec(t, "DELETE FROM topics WHERE id = ?", topic)
	if got := f.linkCount(t); got != 0 {
		t.Errorf("links after deleting the topic = %d, want 0", got)
	}
}
