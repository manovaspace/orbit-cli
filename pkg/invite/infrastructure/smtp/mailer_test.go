package smtp

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"testing"

	"github.com/manovaspace/orbit-cli/pkg/invite/domain"
	"time"
)

// startMockSMTPServer starts a minimal in-memory SMTP server for testing.
func startMockSMTPServer(t *testing.T) (string, func()) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on local port: %v", err)
	}

	receivedData := make([]string, 0)
	done := make(chan struct{})

	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)

				// Initial greeting
				_, _ = w.WriteString("220 mock.smtp.orbit Service Ready\r\n")
				_ = w.Flush()

				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					fields := strings.Fields(line)
					if len(fields) == 0 {
						continue
					}
					cmd := strings.ToUpper(fields[0])

					switch cmd {
					case "HELO", "EHLO":
						_, _ = w.WriteString("250-mock.smtp.orbit\r\n250 HELP\r\n")
						_ = w.Flush()
					case "MAIL":
						_, _ = w.WriteString("250 OK\r\n")
						_ = w.Flush()
					case "RCPT":
						_, _ = w.WriteString("250 OK\r\n")
						_ = w.Flush()
					case "DATA":
						_, _ = w.WriteString("354 Start mail input; end with <CRLF>.<CRLF>\r\n")
						_ = w.Flush()

						var bodyLines []string
						for {
							dataLine, err := r.ReadString('\n')
							if err != nil {
								return
							}
							if dataLine == ".\r\n" || dataLine == ".\n" {
								break
							}
							bodyLines = append(bodyLines, dataLine)
						}
						receivedData = append(receivedData, strings.Join(bodyLines, ""))
						_, _ = w.WriteString("250 OK: queued\r\n")
						_ = w.Flush()
					case "QUIT":
						_, _ = w.WriteString("221 Bye\r\n")
						_ = w.Flush()
						return
					default:
						_, _ = w.WriteString("500 Command unrecognized\r\n")
						_ = w.Flush()
					}
				}
			}(conn)
		}
	}()

	addr := l.Addr().String()
	cleanup := func() {
		_ = l.Close()
		<-done
	}

	return addr, cleanup
}

func generateTestCertificate() (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Orbit Test"},
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost", "127.0.0.1"},
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{derBytes},
		PrivateKey:  priv,
	}, nil
}

func startMockSTARTTLSServer(t *testing.T) (string, func()) {
	cert, err := generateTestCertificate()
	if err != nil {
		t.Fatalf("failed to generate self-signed cert: %v", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen on local port: %v", err)
	}

	done := make(chan struct{})

	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)

				// Greeting
				_, _ = w.WriteString("220 mock.smtp.orbit Service Ready\r\n")
				_ = w.Flush()

				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					fields := strings.Fields(line)
					if len(fields) == 0 {
						continue
					}
					cmd := strings.ToUpper(fields[0])

					switch cmd {
					case "HELO", "EHLO":
						_, _ = w.WriteString("250-mock.smtp.orbit\r\n250-STARTTLS\r\n250 HELP\r\n")
						_ = w.Flush()
					case "STARTTLS":
						_, _ = w.WriteString("220 2.0.0 Ready to start TLS\r\n")
						_ = w.Flush()

						tlsConn := tls.Server(c, tlsConfig)
						if err := tlsConn.Handshake(); err != nil {
							return
						}
						c = tlsConn
						r = bufio.NewReader(tlsConn)
						w = bufio.NewWriter(tlsConn)
					case "MAIL":
						_, _ = w.WriteString("250 OK\r\n")
						_ = w.Flush()
					case "RCPT":
						_, _ = w.WriteString("250 OK\r\n")
						_ = w.Flush()
					case "DATA":
						_, _ = w.WriteString("354 Start mail input; end with <CRLF>.<CRLF>\r\n")
						_ = w.Flush()

						for {
							dataLine, err := r.ReadString('\n')
							if err != nil {
								return
							}
							if dataLine == ".\r\n" || dataLine == ".\n" {
								break
							}
						}
						_, _ = w.WriteString("250 OK: queued\r\n")
						_ = w.Flush()
					case "QUIT":
						_, _ = w.WriteString("221 Bye\r\n")
						_ = w.Flush()
						return
					default:
						_, _ = w.WriteString("500 Command unrecognized\r\n")
						_ = w.Flush()
					}
				}
			}(conn)
		}
	}()

	addr := l.Addr().String()
	cleanup := func() {
		_ = l.Close()
		<-done
	}

	return addr, cleanup
}

func TestSMTPMailer_SendInvite(t *testing.T) {
	addr, cleanup := startMockSMTPServer(t)
	defer cleanup()

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("failed to split host port: %v", err)
	}

	mailer := NewSMTPMailer(MailerConfig{
		Host: host,
		Port: port,
		From: "Orbit <noreply@manova.space>",
	})

	data := domain.EmailData{
		RecipientName:  "Test Dev",
		RecipientEmail: "dev@manova.space",
		Token:          "orbit-inv.test.sig",
		ShortCode:      "999-111",
		ExpiresAt:      time.Now().Add(48 * time.Hour),
		ExpiresInHuman: "48 hours",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := mailer.SendInvite(ctx, "dev@manova.space", data); err != nil {
		t.Fatalf("SendInvite failed: %v", err)
	}
}

func TestSMTPMailer_SendOwnerChallenge(t *testing.T) {
	addr, cleanup := startMockSMTPServer(t)
	defer cleanup()

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("failed to split host port: %v", err)
	}

	mailer := NewSMTPMailer(MailerConfig{
		Host: host,
		Port: port,
		From: "Orbit Platform <noreply@manova.space>",
	})

	data := domain.OwnerChallengeEmailData{
		OwnerEmail:  "admin@example.com",
		OTPCode:     "654321",
		ExpiresIn:   "10 minutes",
		ServerHost:  "mail.manova.space",
		GeneratedAt: time.Now().UTC(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := mailer.SendOwnerChallenge(ctx, "admin@example.com", data); err != nil {
		t.Fatalf("SendOwnerChallenge failed: %v", err)
	}
}

func TestSMTPMailer_STARTTLS(t *testing.T) {
	addr, cleanup := startMockSTARTTLSServer(t)
	defer cleanup()

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("failed to split host port: %v", err)
	}

	mailer := NewSMTPMailer(MailerConfig{
		Host:               host,
		Port:               port,
		From:               "Orbit Platform <noreply@manova.space>",
		InsecureSkipVerify: true,
	})

	data := domain.OwnerChallengeEmailData{
		OwnerEmail:  "owner@manova.space",
		OTPCode:     "888999",
		ExpiresIn:   "10 minutes",
		ServerHost:  host,
		GeneratedAt: time.Now().UTC(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := mailer.SendOwnerChallenge(ctx, "owner@manova.space", data); err != nil {
		t.Fatalf("SendOwnerChallenge with STARTTLS failed: %v", err)
	}
}

func TestNewSMTPMailer_Defaults(t *testing.T) {
	mailer := NewSMTPMailer(MailerConfig{})
	if mailer.cfg.Host != "mail.manova.space" {
		t.Errorf("expected default host mail.manova.space, got %s", mailer.cfg.Host)
	}
	if mailer.cfg.Port != "587" {
		t.Errorf("expected default port 587, got %s", mailer.cfg.Port)
	}
	if mailer.cfg.From != "Orbit Platform <noreply@manova.space>" {
		t.Errorf("expected default from 'Orbit Platform <noreply@manova.space>', got %s", mailer.cfg.From)
	}
}

func TestNewMailerFromEnv(t *testing.T) {
	t.Setenv("ORBIT_SMTP_HOST", "mail.example.com")
	t.Setenv("ORBIT_SMTP_PORT", "2525")
	t.Setenv("ORBIT_SMTP_FROM", "custom@manova.space")

	mailer := NewMailerFromEnv()
	if mailer.cfg.Host != "mail.example.com" {
		t.Errorf("expected host mail.example.com, got %s", mailer.cfg.Host)
	}
	if mailer.cfg.Port != "2525" {
		t.Errorf("expected port 2525, got %s", mailer.cfg.Port)
	}
	if mailer.cfg.From != "custom@manova.space" {
		t.Errorf("expected from custom@manova.space, got %s", mailer.cfg.From)
	}
}

func TestNewMailerFromEnv_Defaults(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("XDG_CONFIG_HOME", tempDir)
	t.Setenv("ORBIT_SMTP_HOST", "")
	t.Setenv("ORBIT_SMTP_PORT", "")
	t.Setenv("ORBIT_SMTP_USER", "")
	t.Setenv("ORBIT_SMTP_PASS", "")
	t.Setenv("ORBIT_SMTP_FROM", "")

	mailer := NewMailerFromEnv()
	if mailer.cfg.Host != "mail.manova.space" {
		t.Errorf("expected host mail.manova.space, got %s", mailer.cfg.Host)
	}
	if mailer.cfg.Port != "587" {
		t.Errorf("expected port 587, got %s", mailer.cfg.Port)
	}
	if mailer.cfg.From != "Orbit Platform <noreply@manova.space>" {
		t.Errorf("expected from 'Orbit Platform <noreply@manova.space>', got %s", mailer.cfg.From)
	}
}

func TestSMTPMailer_SendOwnerChallenge_EmptyRecipient(t *testing.T) {
	mailer := NewSMTPMailer(MailerConfig{})
	data := domain.OwnerChallengeEmailData{
		OTPCode: "123456",
	}
	err := mailer.SendOwnerChallenge(context.Background(), "", data)
	if err == nil {
		t.Fatal("expected error for empty recipient email, got nil")
	}
}

func TestSMTPMailer_RejectsHeaderInjection(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()

	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		accepted <- struct{}{}
	}()

	host, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}

	cases := []struct {
		name    string
		from    string
		to      string
		subject string
	}{
		{"CRLF in From", "Orbit <noreply@manova.space>\r\nBcc: evil@example.com", "dev@manova.space", "ok"},
		{"LF in From", "Orbit <noreply@manova.space>\nBcc: evil@example.com", "dev@manova.space", "ok"},
		{"CRLF in Subject", "Orbit <noreply@manova.space>", "dev@manova.space", "Hello\r\nBcc: evil@example.com"},
		{"LF in Subject", "Orbit <noreply@manova.space>", "dev@manova.space", "Hello\nX-Injected: 1"},
		{"CRLF in To", "Orbit <noreply@manova.space>", "dev@manova.space\r\nBcc: evil@example.com", "ok"},
		{"NUL in Subject", "Orbit <noreply@manova.space>", "dev@manova.space", "Hello\x00World"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mailer := NewSMTPMailer(MailerConfig{
				Host: host,
				Port: port,
				From: tc.from,
			})
			err := mailer.sendMultipartEmail(context.Background(), tc.to, tc.subject, "text", "<p>html</p>")
			if err == nil {
				t.Fatalf("expected header injection error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), "header") {
				t.Errorf("expected header validation error, got: %v", err)
			}
			select {
			case <-accepted:
				t.Fatalf("mailer connected to SMTP server despite invalid header in %s", tc.name)
			default:
			}
		})
	}
}

func TestSMTPMailer_NonLoopbackRequiresSTARTTLS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()

	dataCalled := make(chan bool, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		w := bufio.NewWriter(conn)
		_, _ = w.WriteString("220 mock.remote.smtp Ready\r\n")
		_ = w.Flush()
		sawData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				dataCalled <- sawData
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
				_, _ = w.WriteString("250-mock.remote.smtp\r\n250 HELP\r\n")
			case strings.HasPrefix(cmd, "DATA"):
				sawData = true
				_, _ = w.WriteString("354 go\r\n")
			case strings.HasPrefix(cmd, "QUIT"):
				_, _ = w.WriteString("221 Bye\r\n")
				_ = w.Flush()
				dataCalled <- sawData
				return
			default:
				_, _ = w.WriteString("250 OK\r\n")
			}
			_ = w.Flush()
		}
	}()

	mailer := NewSMTPMailer(MailerConfig{
		Host: "mail.example.com",
		Port: "587",
		From: "Orbit <noreply@manova.space>",
	})
	err = mailer.sendMultipartEmailTo(context.Background(), l.Addr().String(), true, "dev@manova.space", "Subject", "text", "<p>html</p>")
	if err == nil {
		t.Fatal("expected STARTTLS required error, got nil")
	}
	if !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("expected STARTTLS error, got: %v", err)
	}
	select {
	case sawData := <-dataCalled:
		if sawData {
			t.Fatal("SMTP DATA was sent without STARTTLS")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mock SMTP server")
	}
}

func TestIsLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"LOCALHOST", true},
		{"127.0.0.1", true},
		{"127.0.0.2", true},
		{"::1", true},
		{"127.0.0.1.evil.example", false},
		{"mail.manova.space", false},
		{"192.168.1.10", false},
	}
	for _, tc := range tests {
		if got := isLoopbackHost(tc.host); got != tc.want {
			t.Errorf("isLoopbackHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
