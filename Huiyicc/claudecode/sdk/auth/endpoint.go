// Package auth owns this application's API credentials. It never reads another
// client's credential files or implements subscription-account login.
package auth

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const DefaultEndpoint = "https://api.anthropic.com"

// Endpoint validates a Messages endpoint and returns its canonical base and
// credential origin. Explicit HTTP endpoints remain supported like TS.
func Endpoint(raw string) (base, origin string, err error) {
	if raw == "" {
		raw = DefaultEndpoint
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", "", fmt.Errorf("API endpoint must be an absolute URL without credentials, query or fragment")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", "", fmt.Errorf("API endpoint requires HTTP or HTTPS")
	}
	port := u.Port()
	if port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http" {
		port = ""
	}
	u.Host = host
	if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if port != "" {
		u.Host += ":" + port
	}
	origin = u.Scheme + "://" + u.Host
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), origin, nil
}

// BindHTTPClient clones the supplied client and prevents credentials (including
// custom headers) from following cross-origin redirects, even to a subdomain.
func BindHTTPClient(client *http.Client, origin string) *http.Client {
	copy := *client
	prior := copy.CheckRedirect
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		_, next, err := Endpoint(req.URL.Scheme + "://" + req.URL.Host)
		if err != nil || next != origin {
			return fmt.Errorf("API redirect to a different origin refused")
		}
		if prior != nil {
			return prior(req, via)
		}
		if len(via) >= 10 {
			return fmt.Errorf("too many API redirects")
		}
		return nil
	}
	return &copy
}
