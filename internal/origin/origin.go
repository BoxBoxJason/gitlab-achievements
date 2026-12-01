// Package origin parses web origins (scheme://host[:port]).
package origin

import (
	"net/url"
	"strings"
)

// Of returns the lowercased origin of an absolute http(s) URL. Whatever
// follows the host is ignored.
func Of(raw string) (string, bool) {
	_, origin, ok := parseURL(raw)

	return origin, ok
}

// Parse returns the lowercased origin raw spells out, when raw is a bare
// origin: a scheme and a host followed by at most a trailing slash.
func Parse(raw string) (string, bool) {
	parsed, origin, ok := parseURL(raw)
	if !ok || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", false
	}

	if strings.TrimRight(parsed.Path, "/") != "" {
		return "", false
	}

	return origin, true
}

// parseURL checks raw is an absolute http(s) URL without credentials and
// returns it with its lowercased origin.
func parseURL(raw string) (*url.URL, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return nil, "", false
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, "", false
	}

	return parsed, scheme + "://" + strings.ToLower(parsed.Host), true
}
