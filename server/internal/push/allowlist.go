package push

import (
	"net/url"
	"strings"
)

// The only hosts a Web Push endpoint may point to. The list lives here and
// nowhere else; registration (AllowedEndpoint) and the sender both use it.
//
//	fcm.googleapis.com                     Chrome, Edge, Brave, Opera, Samsung Internet (FCM Web Push)
//	updates.push.services.mozilla.com      Firefox desktop and Android (autopush)
//	*.push.services.mozilla.com            other autopush hosts of Mozilla
//	web.push.apple.com                     Safari / iOS web push (Apple)
//	*.notify.windows.com                   Windows Notification Service (legacy Edge, WNS)
//
// Safari uses only web.push.apple.com, so there is no *.push.apple.com entry
// (that domain also holds APNs hosts that are not Web Push services).
var (
	allowedHosts = map[string]bool{
		"fcm.googleapis.com":                true,
		"updates.push.services.mozilla.com": true,
		"web.push.apple.com":                true,
	}
	allowedSuffixes = []string{".push.services.mozilla.com", ".notify.windows.com"}
)

// AllowedHost reports whether host (no port) is a known Web Push service. It
// matches whole labels only, so "fcm.googleapis.com.evil.tld" and
// "evilfcm.googleapis.com" are refused, and so is an IP literal.
func AllowedHost(host string) bool {
	host = strings.ToLower(host)
	if allowedHosts[host] {
		return true
	}
	for _, sfx := range allowedSuffixes {
		if strings.HasSuffix(host, sfx) && len(host) > len(sfx) && !strings.Contains(host[:len(host)-len(sfx)], "..") &&
			!strings.HasPrefix(host, ".") {
			return true
		}
	}
	return false
}

// AllowedEndpoint reports whether ep is a valid endpoint (ValidEndpoint) on an
// allowed push host. Mock mode never reaches the server (the web mock keeps
// subscriptions in the browser), and development uses the real browser
// endpoints, which are all on this list.
func AllowedEndpoint(ep string) bool {
	if !ValidEndpoint(ep) {
		return false
	}
	u, err := url.Parse(ep)
	if err != nil {
		return false
	}
	return AllowedHost(u.Hostname())
}
