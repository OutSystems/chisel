package e2e_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	chclient "github.com/jpillora/chisel/client"
	chserver "github.com/jpillora/chisel/server"
)

// A client which sends the expected token tunnels normally. The client needs
// no new flag to do it: --header already carries the value, which is what
// makes the server-side check deployable without touching clients.
func TestTokenHeaderAccepted(t *testing.T) {
	tmpPort := availablePort()
	teardown := simpleSetup(t,
		&chserver.Config{
			KeySeed: "foobar",
			Token:   "s3cret",
		},
		&chclient.Config{
			Remotes: []string{"0.0.0.0:" + tmpPort + ":127.0.0.1:$FILEPORT"},
			Headers: http.Header{"token": []string{"s3cret"}},
		})
	defer teardown()
	result, err := post("http://localhost:"+tmpPort, "foo")
	if err != nil {
		t.Fatal(err)
	}
	if result != "foo!" {
		t.Fatalf("expected exclamation mark added, got %q", result)
	}
}

// A server without a token ignores the header, so a client that sends one
// keeps working. This is the state every existing deployment is in.
func TestTokenHeaderIgnoredWhenServerHasNoToken(t *testing.T) {
	tmpPort := availablePort()
	teardown := simpleSetup(t,
		&chserver.Config{KeySeed: "foobar"},
		&chclient.Config{
			Remotes: []string{"0.0.0.0:" + tmpPort + ":127.0.0.1:$FILEPORT"},
			Headers: http.Header{"token": []string{"s3cret"}},
		})
	defer teardown()
	result, err := post("http://localhost:"+tmpPort, "foo")
	if err != nil {
		t.Fatal(err)
	}
	if result != "foo!" {
		t.Fatalf("expected exclamation mark added, got %q", result)
	}
}

// Without the token the client never gets a session. It is told so by the
// upgrade failing, not by a dead tunnel, so it never binds its remote.
func TestTokenHeaderRefused(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers http.Header
	}{
		{name: "no header"},
		{name: "wrong value", headers: http.Header{"token": []string{"guess"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			server, err := chserver.NewServer(&chserver.Config{
				KeySeed: "foobar",
				Reverse: true,
				Token:   "s3cret",
			})
			if err != nil {
				t.Fatal(err)
			}
			port := availablePort()
			if err := server.StartContext(ctx, "127.0.0.1", port); err != nil {
				t.Fatal(err)
			}
			defer server.Close()

			//give up after the first refusal instead of retrying
			//forever, so the failure is observable from the test
			client, err := chclient.NewClient(&chclient.Config{
				Fingerprint:   server.GetFingerprint(),
				Server:        "http://127.0.0.1:" + port,
				Remotes:       []string{"0.0.0.0:" + availablePort() + ":127.0.0.1:1"},
				Headers:       c.headers,
				MaxRetryCount: 0,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Start(ctx); err != nil {
				t.Fatal(err)
			}
			err = client.Wait()
			if err == nil {
				t.Fatal("client connected without the token")
			}
			if !strings.Contains(err.Error(), "connection attempts exhausted") {
				t.Fatalf("unexpected client error: %v", err)
			}
		})
	}
}
