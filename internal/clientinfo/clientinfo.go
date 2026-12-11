// Package clientinfo는 요청에서 AI 판정에 쓸 기기와 국가 정보를 뽑는다.
package clientinfo

import (
	"log"
	"net/netip"
	"strings"

	"github.com/oschwald/maxminddb-golang/v2"
)

type Device struct{ OS, Browser, Type string }

// 순서가 중요하다. 예: Edge의 User-Agent에는 Chrome과 Safari도 들어 있다.
var (
	osRules = [][2]string{
		{"iPhone", "iOS"}, {"iPad", "iOS"}, {"Android", "Android"},
		{"Windows", "Windows"}, {"Macintosh", "macOS"}, {"Linux", "Linux"},
	}
	browserRules = [][2]string{
		{"Edg", "Edge"}, {"OPR/", "Opera"}, {"Whale/", "Whale"}, {"SamsungBrowser/", "Samsung Internet"},
		{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	}
)

func match(ua string, rules [][2]string) string {
	for _, r := range rules {
		if strings.Contains(ua, r[0]) {
			return r[1]
		}
	}
	return ""
}

// ParseUserAgent는 OS나 브라우저를 모르면 빈 Device를 반환한다.
func ParseUserAgent(ua string) Device {
	d := Device{OS: match(ua, osRules), Browser: match(ua, browserRules), Type: "desktop"}
	if d.OS == "" || d.Browser == "" {
		return Device{}
	}
	switch {
	case strings.Contains(ua, "iPad"), d.OS == "Android" && !strings.Contains(ua, "Mobile"):
		d.Type = "tablet"
	case d.OS == "Android", d.OS == "iOS":
		d.Type = "mobile"
	}
	return d
}

// Geo는 IP로 국가를 찾는다. DB가 없으면 항상 빈 문자열을 반환한다.
type Geo struct{ db *maxminddb.Reader }

func OpenGeo(path string) Geo {
	if path == "" {
		log.Print("경고: GEOIP_DB가 설정되지 않아 국가 기반 탐지가 꺼짐")
		return Geo{}
	}
	db, err := maxminddb.Open(path)
	if err != nil {
		log.Printf("경고: GeoIP DB를 열 수 없어 국가 기반 탐지가 꺼짐: %v", err)
		return Geo{}
	}
	return Geo{db}
}

// Country는 ISO 국가 코드(예: "KR")를 반환하고, 모르면 빈 문자열을 반환한다.
func (g Geo) Country(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if g.db == nil || err != nil {
		return ""
	}
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := g.db.Lookup(addr.Unmap()).Decode(&rec); err != nil || rec.Country.ISOCode == "ZZ" {
		return ""
	}
	return rec.Country.ISOCode
}
