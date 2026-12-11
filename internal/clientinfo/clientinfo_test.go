package clientinfo

import (
	"os"
	"testing"
)

func TestParseUserAgent(t *testing.T) {
	const webkit = "AppleWebKit/537.36 (KHTML, like Gecko) "
	const win = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
	const mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) "
	const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) "
	const android = "Mozilla/5.0 (Linux; Android 15; SM-S928N) " + webkit
	tests := []struct {
		ua   string
		want Device
	}{
		{win + webkit + "Chrome/143.0.0.0 Safari/537.36", Device{"Windows", "Chrome", "desktop"}},
		{win + webkit + "Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0", Device{"Windows", "Edge", "desktop"}},
		{win + webkit + "Chrome/143.0.0.0 Safari/537.36 OPR/120.0.0.0", Device{"Windows", "Opera", "desktop"}},
		{win + webkit + "Chrome/143.0.0.0 Whale/4.0.0.0 Safari/537.36", Device{"Windows", "Whale", "desktop"}},
		{win + "Gecko/20100101 Firefox/140.0", Device{"Windows", "Firefox", "desktop"}},
		{mac + "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15", Device{"macOS", "Safari", "desktop"}},
		{iphone + "Version/18.0 Mobile/15E148 Safari/604.1", Device{"iOS", "Safari", "mobile"}},
		{iphone + "CriOS/143.0.0.0 Mobile/15E148 Safari/604.1", Device{"iOS", "Chrome", "mobile"}},
		{iphone + "FxiOS/140.0 Mobile/15E148 Safari/605.1.15", Device{"iOS", "Firefox", "mobile"}},
		{android + "Chrome/143.0.0.0 Mobile Safari/537.36", Device{"Android", "Chrome", "mobile"}},
		{android + "SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36", Device{"Android", "Samsung Internet", "mobile"}},
		{"Mozilla/5.0 (Linux; Android 15; SM-X910) " + webkit + "Chrome/143.0.0.0 Safari/537.36", Device{"Android", "Chrome", "tablet"}},
		{"Mozilla/5.0 (X11; Linux x86_64) " + webkit + "Chrome/143.0.0.0 Safari/537.36", Device{"Linux", "Chrome", "desktop"}},
		// 값을 모르면 빈 문자열이어야 AI 서버가 '처음 보는 기기'로 오해하지 않는다.
		{"curl/8.7.1", Device{}},
		{"", Device{}},
	}
	for _, tt := range tests {
		if got := ParseUserAgent(tt.ua); got != tt.want {
			t.Errorf("%q\n got %+v\nwant %+v", tt.ua, got, tt.want)
		}
	}
}

func TestCountryWithoutDB(t *testing.T) {
	for _, path := range []string{"", "/no/such/file"} {
		if got := OpenGeo(path).Country("8.8.8.8"); got != "" {
			t.Errorf("OpenGeo(%q).Country = %q, want 빈 문자열", path, got)
		}
	}
}

// GEOIP_DB=<파일> go test ./internal/clientinfo 로 실제 DB를 확인한다.
func TestCountryWithDB(t *testing.T) {
	path := os.Getenv("GEOIP_DB")
	if path == "" {
		t.Skip("GEOIP_DB 없음")
	}
	g := OpenGeo(path)
	for ip, want := range map[string]string{
		"168.126.63.1": "KR", "8.8.8.8": "US",
		"127.0.0.1": "", "172.18.0.1": "", "": "", "garbage": "",
	} {
		if got := g.Country(ip); got != want {
			t.Errorf("Country(%q) = %q, want %q", ip, got, want)
		}
	}
}
