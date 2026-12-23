package sandbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/netutil"
)

func validDomainPattern(s string) bool {
	if s == "*" {
		return true
	}
	s = strings.TrimPrefix(s, "*.")
	if net.ParseIP(strings.Trim(s, "[]")) != nil {
		return true
	}
	return s != "" && !strings.ContainsAny(s, " /\\:@?#\t\r\n*") && !strings.HasPrefix(s, ".") && !strings.HasSuffix(s, ".")
}
func domainMatches(host, pattern string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	pattern = strings.ToLower(pattern)
	if pattern == "*" {
		return true
	}
	if strings.HasPrefix(pattern, "*.") {
		return strings.HasSuffix(host, pattern[1:]) && host != pattern[2:]
	}
	return host == strings.Trim(pattern, "[]")
}
func (e *Executor) allowedHost(host string) bool {
	for _, pattern := range e.policy.DeniedDomains {
		if domainMatches(host, pattern) {
			return false
		}
	}
	for _, pattern := range e.policy.AllowedDomains {
		if domainMatches(host, pattern) {
			return true
		}
	}
	return false
}
func (e *Executor) AllowsHost(host string) bool { return !e.Enabled() || e.allowedHost(host) }

// HTTPTransport applies the same domain/address policy to host-side WebFetch.
// Model API and configured remote MCP connections remain controller operations.
func (e *Executor) HTTPTransport() *http.Transport {
	return &http.Transport{DialContext: e.dialAllowed, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
}

// dialAllowed resolves once and dials the validated address, avoiding a second
// DNS lookup after policy checks. Private addresses need an explicit IP (or
// localhost) allow rule; wildcards cannot open access to the host's intranet.
func (e *Executor) dialAllowed(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return nil, fmt.Errorf("invalid proxy port")
	}
	if !e.allowedHost(host) {
		return nil, fmt.Errorf("sandbox network policy denied host")
	}
	privateAllowed := false
	if net.ParseIP(host) != nil || strings.EqualFold(host, "localhost") {
		for _, pattern := range e.policy.AllowedDomains {
			if strings.EqualFold(strings.Trim(pattern, "[]"), host) {
				privateAllowed = true
			}
		}
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	for _, address := range ips {
		ip := address.IP
		if !privateAllowed && (!ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, fmt.Errorf("sandbox proxy could not connect to an allowed address")
}

func (e *Executor) startProxy(network, address string) (func(), error) {
	listener, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	// Bound connections before parsing headers; a handler semaphore alone
	// would still allow unbounded slow or idle clients from the workload.
	listener = netutil.LimitListener(listener, 64)
	transport := &http.Transport{DialContext: e.dialAllowed, MaxIdleConns: 16, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	active := make(chan struct{}, 64)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 64 << 10}
	server.ConnState = func(c net.Conn, state http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		if state == http.StateClosed {
			delete(connections, c)
		} else {
			connections[c] = true
		}
	}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			http.Error(w, "sandbox proxy is busy", 503)
			return
		}
		if r.Method == http.MethodConnect {
			upstream, err := e.dialAllowed(r.Context(), "tcp", r.Host)
			if err != nil {
				http.Error(w, "sandbox network policy denied connection", 403)
				return
			}
			defer upstream.Close()
			client, buffer, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer func() { client.Close(); mu.Lock(); delete(connections, client); mu.Unlock() }()
			deadline := time.Now().Add(10 * time.Minute)
			client.SetDeadline(deadline)
			upstream.SetDeadline(deadline)
			if _, err := buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
				return
			}
			if err := buffer.Flush(); err != nil {
				return
			}
			done := make(chan struct{})
			go func() { io.Copy(upstream, buffer); upstream.Close(); close(done) }()
			io.Copy(client, upstream)
			client.Close()
			<-done
			return
		}
		if (r.URL.Scheme != "http" && r.URL.Scheme != "https") || r.URL.User != nil || !e.allowedHost(r.URL.Hostname()) {
			http.Error(w, "sandbox network policy denied request", 403)
			return
		}
		out := r.Clone(r.Context())
		out.RequestURI = ""
		out.Host = r.URL.Host
		stripHopHeaders(out.Header)
		response, err := transport.RoundTrip(out)
		if err != nil {
			http.Error(w, "sandbox proxy could not complete request", 502)
			return
		}
		defer response.Body.Close()
		stripHopHeaders(response.Header)
		for key, values := range response.Header {
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
		w.WriteHeader(response.StatusCode)
		io.Copy(w, response.Body)
	})
	go server.Serve(listener)
	return func() {
		server.Close()
		transport.CloseIdleConnections()
		mu.Lock()
		for c := range connections {
			c.Close()
		}
		mu.Unlock()
	}, nil
}
func stripHopHeaders(h http.Header) {
	for _, key := range strings.Split(h.Get("Connection"), ",") {
		h.Del(strings.TrimSpace(key))
	}
	for _, key := range []string{"Connection", "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization", "Keep-Alive", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(key)
	}
}
