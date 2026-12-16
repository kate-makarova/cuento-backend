package Services

import "strings"

// BotInfo says whether a request came from a crawler and, if it is a known one, its display name.
type BotInfo struct {
	IsBot bool
	Name  string // empty for an unrecognised bot
}

type knownBot struct {
	token string // lowercase substring of the User-Agent
	name  string
}

// knownBots is checked in order, so more specific tokens go first.
var knownBots = []knownBot{
	{"googlebot", "Google"},
	{"google-inspectiontool", "Google"},
	{"googleother", "Google"},
	{"adsbot-google", "Google"},
	{"mediapartners-google", "Google"},
	{"bingbot", "Bing"},
	{"yandex", "Yandex"},
	{"baiduspider", "Baidu"},
	{"duckduckbot", "DuckDuckGo"},
	{"applebot", "Apple"},
	{"facebookexternalhit", "Facebook"},
	{"meta-externalagent", "Meta"},
	{"twitterbot", "Twitter"},
	{"gptbot", "OpenAI"},
	{"chatgpt-user", "OpenAI"},
	{"oai-searchbot", "OpenAI"},
	{"claudebot", "Anthropic"},
	{"claude-user", "Anthropic"},
	{"claude-searchbot", "Anthropic"},
	{"ahrefsbot", "Ahrefs"},
	{"semrushbot", "Semrush"},
	{"petalbot", "Petal"},
	{"bytespider", "ByteDance"},
	{"headlesschrome", "Headless Chrome"},
}

// genericBotTokens catch unnamed crawlers. "bot" alone is avoided because it matches
// real devices such as CUBOT phones.
var genericBotTokens = []string{"bot/", "bot;", "bot)", "crawler", "spider", "slurp"}

// DetectBot classifies a User-Agent. An empty User-Agent counts as an unnamed bot,
// since every real browser sends one.
func DetectBot(userAgent string) BotInfo {
	ua := strings.ToLower(strings.TrimSpace(userAgent))
	if ua == "" {
		return BotInfo{IsBot: true}
	}
	for _, b := range knownBots {
		if strings.Contains(ua, b.token) {
			return BotInfo{IsBot: true, Name: b.name}
		}
	}
	for _, token := range genericBotTokens {
		if strings.Contains(ua, token) {
			return BotInfo{IsBot: true}
		}
	}
	return BotInfo{}
}
