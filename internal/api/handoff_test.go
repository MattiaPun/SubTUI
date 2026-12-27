package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	previous := AppServerConfig
	t.Cleanup(func() { AppServerConfig = previous })
	AppServerConfig.Server = Server{URL: server.URL, AuthMethod: "hashed", Username: "u", PasswordToken: "secret-token", PasswordSalt: "secret-salt"}
	AppServerConfig.Security.RedactCredentialsInLogs = true
}

func TestLoadDeviceKeepsID(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	first, second := LoadDevice(), LoadDevice()
	if !deviceIDPattern.MatchString(first.ID) || len(first.ID) != 36 {
		t.Errorf("device ID %q is not a UUID", first.ID)
	}
	if first.ID != second.ID {
		t.Errorf("device ID changed from %q to %q", first.ID, second.ID)
	}
}

func TestConnectionErrorsHideCredentials(t *testing.T) {
	serve(t, nil)
	AppServerConfig.Server.URL = "http://127.0.0.1:1"
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	_, getErr := subsonicGET("/ping", nil)
	_, postErr := subsonicPOST("/ping", nil)
	_, coverErr := SubsonicCoverArt("1", 1)
	for _, err := range []error{getErr, postErr, coverErr} {
		if err == nil {
			t.Fatal("expected a connection error")
		}
		if text := err.Error() + logged.String(); strings.Contains(text, "secret") {
			t.Errorf("credentials in %q", text)
		}
	}
}

func TestClaimAfterLostResponse(t *testing.T) {
	var sources []string
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		sources = append(sources, r.FormValue("fromDeviceId"))
		switch len(sources) {
		case 1:
			w.WriteHeader(http.StatusBadGateway)
		case 2:
			_, _ = fmt.Fprint(w, `{"subsonic-response":{"status":"failed","error":{"code":70,"message":"none"}}}`)
		default:
			_, _ = fmt.Fprint(w, `{"subsonic-response":{"status":"ok","playbackSession":{"epoch":1798389895300,"entry":[{"id":"a"}]}}}`)
		}
	})

	session, err := Device{ID: "me"}.Claim("phone", 0)
	if err != nil || session.Epoch != 1798389895300 {
		t.Fatalf("claim = %+v, %v", session, err)
	}
	if got := strings.Join(sources, " "); got != "phone phone me" {
		t.Errorf("claimed from %q", got)
	}
}

func TestClaimConflictAfterLostResponse(t *testing.T) {
	for movedTo, want := range map[string]string{
		"me":     "phone:7 phone:7 me:",
		"tablet": "phone:7 phone:7",
	} {
		var claims []string
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			claims = append(claims, r.FormValue("fromDeviceId")+":"+r.FormValue("fromEpoch"))
			switch len(claims) {
			case 1:
				w.WriteHeader(http.StatusBadGateway)
			case 2:
				_, _ = fmt.Fprintf(w, `{"subsonic-response":{"status":"failed","error":{"code":0,"message":"rejected"},
					"playbackConflict":{"reason":"moved","movedToDeviceId":%q}}}`, movedTo)
			default:
				_, _ = fmt.Fprint(w, `{"subsonic-response":{"status":"ok","playbackSession":{"epoch":9,"entry":[{"id":"a"}]}}}`)
			}
		})

		session, err := Device{ID: "me"}.Claim("phone", 7)
		if movedTo == "me" && (err != nil || session.Epoch != 9) {
			t.Errorf("moved to me: claim = %+v, %v", session, err)
		}
		var answer *HandoffError
		if movedTo != "me" && (!errors.As(err, &answer) || answer.Conflict == nil) {
			t.Errorf("moved to %s: error = %v", movedTo, err)
		}
		if got := strings.Join(claims, " "); got != want {
			t.Errorf("moved to %s: claims = %q, want %q", movedTo, got, want)
		}
	}
}

func TestEvents(t *testing.T) {
	previous := eventSilence
	eventSilence = 100 * time.Millisecond
	defer func() { eventSilence = previous }()

	serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, ": keepalive\n\nevent: sessions\ndata: {\"moved\":{\"epoch\":7,\"toDeviceId\":\"phone\"}}\n\n")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})

	var got []PlaybackSnapshot
	start := time.Now()
	err := Device{ID: "me"}.Events(context.Background(), func(s PlaybackSnapshot) { got = append(got, s) })
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("a silent stream ended with %v after %v", err, time.Since(start))
	}
	if len(got) != 1 || got[0].Moved.Epoch != 7 || got[0].Moved.ToDeviceID != "phone" {
		t.Errorf("events = %+v", got)
	}
}
