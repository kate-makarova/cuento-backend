package Services

import "testing"

func TestDetectBot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		userAgent string
		expected  BotInfo
	}{
		{"googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", BotInfo{true, "Google"}},
		{"googlebot smartphone rendering", "Mozilla/5.0 (Linux; Android 6.0.1; Nexus 5X Build/MMB29P) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", BotInfo{true, "Google"}},
		{"google inspection tool", "Mozilla/5.0 (compatible; Google-InspectionTool/1.0;)", BotInfo{true, "Google"}},
		{"bingbot", "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)", BotInfo{true, "Bing"}},
		{"yandex", "Mozilla/5.0 (compatible; YandexBot/3.0; +http://yandex.com/bots)", BotInfo{true, "Yandex"}},
		{"openai", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.1; +https://openai.com/gptbot", BotInfo{true, "OpenAI"}},
		{"anthropic", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; ClaudeBot/1.0; +claudebot@anthropic.com)", BotInfo{true, "Anthropic"}},
		{"facebook", "facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", BotInfo{true, "Facebook"}},
		{"headless chrome", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/120.0.0.0 Safari/537.36", BotInfo{true, "Headless Chrome"}},
		{"case insensitive", "MOZILLA/5.0 (COMPATIBLE; GOOGLEBOT/2.1)", BotInfo{true, "Google"}},
		{"generic bot", "Mozilla/5.0 (compatible; SomeNewBot/1.0)", BotInfo{true, ""}},
		{"generic crawler", "MyCrawler 2.0", BotInfo{true, ""}},
		{"generic spider", "random-spider", BotInfo{true, ""}},
		{"empty user agent", "", BotInfo{true, ""}},
		{"whitespace user agent", "   ", BotInfo{true, ""}},
		{"chrome", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", BotInfo{}},
		{"firefox", "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", BotInfo{}},
		{"safari ios", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", BotInfo{}},
		{"yandex browser is not a bot", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 YaBrowser/24.12.0.0 Safari/537.36", BotInfo{}},
		{"cubot phone is not a bot", "Mozilla/5.0 (Linux; Android 10; CUBOT X30) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36", BotInfo{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := DetectBot(tt.userAgent); got != tt.expected {
				t.Errorf("DetectBot(%q) = %+v, want %+v", tt.userAgent, got, tt.expected)
			}
		})
	}
}
