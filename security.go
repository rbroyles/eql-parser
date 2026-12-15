package main

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func displayHost(host string) string {
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "localhost"
	}
	return host
}

// localOnly guards the dashboard when it listens only on this computer.
// Binding to 127.0.0.1 already keeps other machines out, but a web page open
// in your browser can still try to reach localhost, so it also:
//   - rejects requests whose Host isn't localhost/127.0.0.1 (stops DNS
//     rebinding tricks that would let a site read your folder listing), and
//   - rejects requests sent from another site's page (Origin mismatch), so a
//     site can't make the app load a file or change settings.
//
// When listening on the network (-host 0.0.0.0) only the Origin check applies.
func localOnly(listenHost string, next http.Handler) http.Handler {
	loopbackOnly := isLoopbackHost(listenHost)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqHost := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			reqHost = h
		}
		if loopbackOnly && !isLoopbackHost(reqHost) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
