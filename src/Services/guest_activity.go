package Services

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const GuestActivityWindow = 10 * time.Minute

type GuestEntry struct {
	ShortID         string
	LastActive      time.Time
	CurrentPageType string
	CurrentPageId   string
	Bot             BotInfo
}

type guestRecord struct {
	lastActive      time.Time
	currentPageType string
	currentPageId   string
	bot             BotInfo
}

type GuestActivityStorage struct {
	mu     sync.Mutex
	guests map[string]*guestRecord // fingerprint hash -> record
}

func NewGuestActivityStorage() *GuestActivityStorage {
	return &GuestActivityStorage{guests: make(map[string]*guestRecord)}
}

func GuestFingerprint(r *http.Request) string {
	raw := fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s",
		r.Header.Get("User-Agent"),
		r.Header.Get("Accept-Language"),
		r.Header.Get("Accept"),
		r.Header.Get("Accept-Encoding"),
		r.Header.Get("X-Screen-Resolution"),
		r.Header.Get("X-Color-Depth"),
		r.Header.Get("Sec-CH-UA"),
	)
	h := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", h)
}

func (s *GuestActivityStorage) Track(fingerprint string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, exists := s.guests[fingerprint]; exists {
		r.lastActive = time.Now()
	}
	// New guests are only created via UpdateLocation (POST /guest/activity),
	// which ensures a page type is always present when a guest is first stored.
}

func (s *GuestActivityStorage) UpdateLocation(fingerprint, pageType, pageId string, bot BotInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, exists := s.guests[fingerprint]; exists {
		r.lastActive = time.Now()
		r.currentPageType = pageType
		r.currentPageId = pageId
		r.bot = bot
	} else {
		s.guests[fingerprint] = &guestRecord{
			lastActive:      time.Now(),
			currentPageType: pageType,
			currentPageId:   pageId,
			bot:             bot,
		}
	}
}

func (s *GuestActivityStorage) GetActiveGuests() []GuestEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-GuestActivityWindow)
	entries := make([]GuestEntry, 0)
	for fp, r := range s.guests {
		if r.lastActive.After(cutoff) {
			entries = append(entries, GuestEntry{
				ShortID:         fp[len(fp)-6:],
				LastActive:      r.lastActive,
				CurrentPageType: r.currentPageType,
				CurrentPageId:   r.currentPageId,
				Bot:             r.bot,
			})
		}
	}
	return entries
}

// Counts returns the number of active human guests and active bots separately.
func (s *GuestActivityStorage) Counts() (guests, bots int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-GuestActivityWindow)
	for _, r := range s.guests {
		if !r.lastActive.After(cutoff) {
			continue
		}
		if r.bot.IsBot {
			bots++
		} else {
			guests++
		}
	}
	return guests, bots
}

func (s *GuestActivityStorage) Cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-GuestActivityWindow)
	for k, r := range s.guests {
		if r.lastActive.Before(cutoff) {
			delete(s.guests, k)
		}
	}
}
