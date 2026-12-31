package chserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	chshare "github.com/jpillora/chisel/share"
	"github.com/jpillora/chisel/share/cio"
	"github.com/jpillora/chisel/share/cnet"
	"github.com/jpillora/chisel/share/settings"
	"golang.org/x/crypto/ssh"
)

func TestLogHandshakeFailureQuotesAuthenticationError(t *testing.T) {
	var logs bytes.Buffer
	logger := cio.NewLoggerFlag("server", 0)
	logger.Debug = true
	logger.SetOutput(&logs)
	s := &Server{Logger: logger}

	username := "mallory\nserver: forged\r\t\x00"
	authErr := fmt.Errorf("invalid authentication for username: %s", username)
	handshakeErr := &ssh.ServerAuthError{Errors: []error{authErr}}
	s.logHandshakeFailure(handshakeErr)

	const wantLog = "server: Failed to handshake (\"[invalid authentication for username: mallory\\nserver: forged\\r\\t\\x00]\")\n"
	if got := logs.String(); got != wantLog {
		t.Fatalf("unexpected handshake failure log:\n got: %q\nwant: %q", got, wantLog)
	}
	if got := strings.Count(logs.String(), "\n"); got != 1 {
		t.Fatalf("authentication error created extra log lines: got %d newlines in %q", got, logs.String())
	}
}

func dialTestServer(t *testing.T, s *Server) ssh.Conn {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(s.handleClientHandler))
	t.Cleanup(ts.Close)
	ws, _, err := (&websocket.Dialer{Subprotocols: []string{chshare.ProtocolVersion}}).
		Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sc, _, reqs, err := ssh.NewClientConn(cnet.NewWebSocketConn(ws), "", &ssh.ClientConfig{
		Auth:            []ssh.AuthMethod{ssh.Password("")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sc.Close() })
	go ssh.DiscardRequests(reqs)
	return sc
}

func TestOutboundChannelFollowsDisableForward(t *testing.T) {
	for _, disableForward := range []bool{false, true} {
		t.Run(fmt.Sprintf("disableForward=%v", disableForward), func(t *testing.T) {
			s, err := NewServer(&Config{KeySeed: "unit", Reverse: true, NoForward: disableForward})
			if err != nil {
				t.Fatal(err)
			}
			target, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			go func() {
				for {
					c, err := target.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
			sc := dialTestServer(t, s)
			//a config with a forward remote is accepted either way
			remote, err := settings.DecodeRemote("127.0.0.1:0:" + target.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			cfg, _ := json.Marshal(settings.Config{Version: "0", Remotes: settings.Remotes{remote}})
			if ok, reply, err := sc.SendRequest("config", true, cfg); err != nil || !ok {
				t.Fatalf("config rejected: %v %q", err, reply)
			}
			ch, _, err := sc.OpenChannel("chisel", []byte(target.Addr().String()))
			if err == nil {
				ch.Close()
			}
			if !disableForward && err != nil {
				t.Fatalf("channel rejected without --disable-forward: %v", err)
			}
			if disableForward && (err == nil || !strings.Contains(err.Error(), "Denied outbound connection")) {
				t.Fatalf("channel not denied with --disable-forward: %v", err)
			}
		})
	}
}

// dialSession dials the way a chisel client does and reports the HTTP status
// of the upgrade, so a refusal can be told apart from a successful session.
func dialSession(t *testing.T, s *Server, h http.Header) (int, error) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(s.handleClientHandler))
	t.Cleanup(ts.Close)
	ws, resp, err := (&websocket.Dialer{Subprotocols: []string{chshare.ProtocolVersion}}).
		Dial("ws"+strings.TrimPrefix(ts.URL, "http"), h)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	if resp == nil {
		return 0, err
	}
	return resp.StatusCode, err
}

func header(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Add(kv[i], kv[i+1])
	}
	return h
}

func TestTokenHeaderCheck(t *testing.T) {
	for _, c := range []struct {
		name       string
		token      string
		headerName string
		send       http.Header
		wantStatus int
	}{
		//no token configured: the server behaves as it always has, with
		//or without a header present. this is the upgrade path for every
		//existing deployment and must never refuse a client
		{name: "disabled/no header", wantStatus: http.StatusSwitchingProtocols},
		{name: "disabled/header ignored", send: header("token", "anything"),
			wantStatus: http.StatusSwitchingProtocols},
		//token configured
		{name: "enabled/match", token: "s3cret", send: header("token", "s3cret"),
			wantStatus: http.StatusSwitchingProtocols},
		{name: "enabled/missing", token: "s3cret",
			wantStatus: http.StatusUnauthorized},
		{name: "enabled/empty value", token: "s3cret", send: header("token", ""),
			wantStatus: http.StatusUnauthorized},
		{name: "enabled/mismatch", token: "s3cret", send: header("token", "guess"),
			wantStatus: http.StatusUnauthorized},
		//a prefix or extension of the token must not be accepted
		{name: "enabled/prefix", token: "s3cret", send: header("token", "s3cr"),
			wantStatus: http.StatusUnauthorized},
		{name: "enabled/suffix", token: "s3cret", send: header("token", "s3cretx"),
			wantStatus: http.StatusUnauthorized},
		//repeated headers let a fronting proxy check one value while this
		//server checks another, so they are refused even when one matches
		{name: "enabled/repeated", token: "s3cret",
			send:       header("token", "s3cret", "token", "guess"),
			wantStatus: http.StatusUnauthorized},
		{name: "enabled/repeated reversed", token: "s3cret",
			send:       header("token", "guess", "token", "s3cret"),
			wantStatus: http.StatusUnauthorized},
		//header lookup is case insensitive, as HTTP requires
		{name: "enabled/odd case", token: "s3cret", send: header("ToKeN", "s3cret"),
			wantStatus: http.StatusSwitchingProtocols},
		//a custom header name
		{name: "custom/match", token: "s3cret", headerName: "X-Gateway-Secret",
			send:       header("X-Gateway-Secret", "s3cret"),
			wantStatus: http.StatusSwitchingProtocols},
		{name: "custom/default header not used", token: "s3cret",
			headerName: "X-Gateway-Secret", send: header("token", "s3cret"),
			wantStatus: http.StatusUnauthorized},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := NewServer(&Config{
				KeySeed: "unit", Reverse: true,
				Token: c.token, TokenHeader: c.headerName,
			})
			if err != nil {
				t.Fatal(err)
			}
			status, err := dialSession(t, s, c.send)
			if status != c.wantStatus {
				t.Fatalf("status = %d (err %v), want %d", status, err, c.wantStatus)
			}
			//a refused caller must not consume a session id, which would
			//mean it had reached the websocket and the SSH handshake
			if c.wantStatus == http.StatusUnauthorized && s.sessCount != 0 {
				t.Fatalf("refused request still opened a session (sessCount=%d)", s.sessCount)
			}
		})
	}
}

// The token guards sessions only. Everything else the server answers is
// reachable with the check on, so health checks and --backend keep working.
func TestTokenHeaderLeavesNonSessionRequestsAlone(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("backend"))
	}))
	defer backend.Close()

	for _, c := range []struct {
		name  string
		proxy string
		path  string
		want  string
	}{
		{name: "health", path: "/health", want: "OK\n"},
		{name: "version", path: "/version", want: chshare.BuildVersion},
		{name: "backend", proxy: backend.URL, path: "/anything", want: "backend"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := NewServer(&Config{KeySeed: "unit", Token: "s3cret", Proxy: c.proxy})
			if err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(http.HandlerFunc(s.handleClientHandler))
			defer ts.Close()
			resp, err := http.Get(ts.URL + c.path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			b, _ := io.ReadAll(resp.Body)
			if string(b) != c.want {
				t.Fatalf("body = %q, want %q", b, c.want)
			}
		})
	}
}

// A websocket using another subprotocol is not a chisel session, so it keeps
// falling through to the proxy/health/404 path rather than being refused.
func TestTokenHeaderIgnoresForeignWebsocket(t *testing.T) {
	s, err := NewServer(&Config{KeySeed: "unit", Token: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(s.handleClientHandler))
	defer ts.Close()
	_, resp, err := (&websocket.Dialer{Subprotocols: []string{"not-chisel"}}).
		Dial("ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err == nil {
		t.Fatal("foreign websocket was upgraded")
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestTokenHeaderNameIsValidated(t *testing.T) {
	if _, err := NewServer(&Config{KeySeed: "unit", Token: "s3cret", TokenHeader: "bad header"}); err == nil {
		t.Fatal("invalid header name accepted")
	}
	//the name is canonicalised once, so lookups and logs agree on it
	s, err := NewServer(&Config{KeySeed: "unit", Token: "s3cret", TokenHeader: "x-GATEWAY-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if s.tokenHeader != "X-Gateway-Secret" {
		t.Fatalf("tokenHeader = %q, want %q", s.tokenHeader, "X-Gateway-Secret")
	}
}

// The token is a secret: a refusal must not echo it back or write it to logs.
func TestTokenHeaderIsNeverDisclosed(t *testing.T) {
	var logs bytes.Buffer
	logger := cio.NewLoggerFlag("server", 0)
	logger.Info = true
	logger.Debug = true
	logger.SetOutput(&logs)
	s, err := NewServer(&Config{KeySeed: "unit", Token: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	s.Logger = logger

	ts := httptest.NewServer(http.HandlerFunc(s.handleClientHandler))
	defer ts.Close()
	_, resp, err := (&websocket.Dialer{Subprotocols: []string{chshare.ProtocolVersion}}).
		Dial("ws"+strings.TrimPrefix(ts.URL, "http"), header("token", "guess"))
	if err == nil {
		t.Fatal("request with a wrong token was upgraded")
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "s3cret") {
		t.Fatalf("response body disclosed the token: %q", body)
	}
	if strings.Contains(logs.String(), "s3cret") {
		t.Fatalf("log disclosed the token: %q", logs.String())
	}
	if !strings.Contains(logs.String(), "mismatch") {
		t.Fatalf("refusal was not logged: %q", logs.String())
	}
}
