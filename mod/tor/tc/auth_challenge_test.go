package tc

import (
	"strings"
	"testing"
)

func TestParseAuthChallengeErrors(t *testing.T) {
	tests := []struct {
		name    string
		lines   []string
		wantErr string
	}{
		{"nil lines", nil, "empty AUTHCHALLENGE reply"},
		{"not a challenge", []string{"OK"}, "unexpected AUTHCHALLENGE reply"},
		{"bad server hash", []string{"AUTHCHALLENGE SERVERHASH=zz SERVERNONCE=00"}, "SERVERHASH:"},
		{"bad server nonce", []string{"AUTHCHALLENGE SERVERHASH=00 SERVERNONCE=zz"}, "SERVERNONCE:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash, nonce, err := parseAuthChallenge(tt.lines)
			if err == nil {
				t.Fatalf("parseAuthChallenge(%q) = (%x, %x, nil); want an error", tt.lines, hash, nonce)
			}
			if !strings.HasPrefix(err.Error(), tt.wantErr) {
				t.Errorf("parseAuthChallenge(%q) error = %q; want prefix %q", tt.lines, err, tt.wantErr)
			}
			if hash != nil || nonce != nil {
				t.Errorf("parseAuthChallenge(%q) returned hash %x, nonce %x; want both nil", tt.lines, hash, nonce)
			}
		})
	}
}

// note: a challenge the client cannot read ends the exchange before the client hash is computed.
func TestAuthenticateWithSafeCookieChallengeErrors(t *testing.T) {
	tests := []struct {
		name    string
		reply   string
		wantErr string
	}{
		{"error reply", "515 Bad\r\n", "Bad"},
		{"unreadable server hash", "250 AUTHCHALLENGE SERVERHASH=zz SERVERNONCE=00\r\n", "SERVERHASH:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, cookie := writeSecret(t, cookieLen)
			conn := newScriptedConn(tt.reply)

			err := New(conn).authenticateWithSafeCookie(&ProtocolInfo{AuthCookieFile: path})
			if err == nil {
				t.Fatal("authenticateWithSafeCookie returned nil error; want an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("authenticateWithSafeCookie error = %q; want it to contain %q", err, tt.wantErr)
			}

			lines := strings.Split(strings.TrimSuffix(conn.written.String(), "\r\n"), "\r\n")
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "AUTHCHALLENGE SAFECOOKIE ") {
				t.Errorf("sent %q; want only the AUTHCHALLENGE line", lines)
			}
			assertNotSent(t, lines, cookie)
		})
	}
}
