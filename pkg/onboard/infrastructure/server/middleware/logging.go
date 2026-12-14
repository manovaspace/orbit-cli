package middleware

import (
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// responseWriter wraps http.ResponseWriter to capture HTTP status code and written byte count.
type responseWriter struct {
	http.ResponseWriter
	statusCode   int
	bytesWritten int64
	wroteHeader  bool
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
		bytesWritten:   0,
		wroteHeader:    false,
	}
}

func (rw *responseWriter) WriteHeader(code int) {
	if !rw.wroteHeader {
		rw.statusCode = code
		rw.wroteHeader = true
		rw.ResponseWriter.WriteHeader(code)
	}
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if !rw.wroteHeader {
		rw.WriteHeader(http.StatusOK)
	}
	n, err := rw.ResponseWriter.Write(b)
	rw.bytesWritten += int64(n)
	return n, err
}

func (rw *responseWriter) Flush() {
	if f, ok := rw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

// Logging returns a middleware that logs HTTP requests with structured JSON via log/slog.
// By default it trusts no proxy headers and logs the direct peer IP from RemoteAddr.
func Logging(logger *slog.Logger) func(http.Handler) http.Handler {
	return LoggingWithProxies(logger, nil)
}

// LoggingWithProxies returns a logging middleware that honors X-Forwarded-For and
// X-Real-IP only when the immediate peer IP matches trustedProxies.
func LoggingWithProxies(logger *slog.Logger, trustedProxies []string) func(http.Handler) http.Handler {
	trustedNets := parseTrustedCIDRs(trustedProxies)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			l := logger
			if l == nil {
				l = slog.Default()
			}

			start := time.Now()
			rw := newResponseWriter(w)

			next.ServeHTTP(rw, r)

			durationMs := float64(time.Since(start).Microseconds()) / 1000.0

			reqID := GetRequestID(r.Context())
			if reqID == "" {
				reqID = r.Header.Get(RequestIDHeader)
			}
			traceID := GetTraceID(r.Context())
			clientIP := extractClientIP(r, trustedNets)

			attrs := []any{
				slog.String("request_id", reqID),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rw.statusCode),
				slog.Float64("duration_ms", durationMs),
				slog.Int64("bytes_written", rw.bytesWritten),
				slog.String("client_ip", clientIP),
				slog.String("user_agent", r.UserAgent()),
			}

			if traceID != "" {
				attrs = append(attrs, slog.String("trace_id", traceID))
			}

			ctx := r.Context()
			if rw.statusCode >= 500 {
				l.ErrorContext(ctx, "HTTP request", attrs...)
			} else if rw.statusCode >= 400 {
				l.WarnContext(ctx, "HTTP request", attrs...)
			} else {
				l.InfoContext(ctx, "HTTP request", attrs...)
			}
		})
	}
}

func parseTrustedCIDRs(cidrs []string) []*net.IPNet {
	var nets []*net.IPNet
	for _, raw := range cidrs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if ip := net.ParseIP(raw); ip != nil {
				if ip.To4() != nil {
					raw += "/32"
				} else {
					raw += "/128"
				}
			}
		}
		if _, ipNet, err := net.ParseCIDR(raw); err == nil && ipNet != nil {
			nets = append(nets, ipNet)
		}
	}
	return nets
}

func isTrustedIP(ip net.IP, trustedNets []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, n := range trustedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func extractClientIP(r *http.Request, trustedNets []*net.IPNet) string {
	if r == nil || r.RemoteAddr == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	remoteIP := net.ParseIP(host)
	if remoteIP == nil {
		return host
	}

	if !isTrustedIP(remoteIP, trustedNets) {
		return remoteIP.String()
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		var ips []net.IP
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			h, _, err := net.SplitHostPort(part)
			if err != nil {
				h = part
			}
			if p := net.ParseIP(h); p != nil {
				ips = append(ips, p)
			}
		}
		for i := len(ips) - 1; i >= 0; i-- {
			if !isTrustedIP(ips[i], trustedNets) {
				return ips[i].String()
			}
		}
		if len(ips) > 0 {
			return ips[0].String()
		}
	}

	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		h, _, err := net.SplitHostPort(xri)
		if err != nil {
			h = xri
		}
		if parsed := net.ParseIP(h); parsed != nil {
			return parsed.String()
		}
	}

	return remoteIP.String()
}
