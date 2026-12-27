package api

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// eventClient has no timeout, since the event stream stays open.
var eventClient = &http.Client{}

// The server sends a keepalive every 15 seconds.
var eventSilence = 45 * time.Second

type PlaybackSession struct {
	DeviceID     string `json:"deviceId"`
	DeviceName   string `json:"deviceName"`
	Online       bool   `json:"online"`
	Epoch        int64  `json:"epoch"`
	State        string `json:"state"`
	TrackID      string `json:"trackId"`
	CurrentIndex int    `json:"currentIndex"`
	PositionMs   int64  `json:"positionMs"`
	Entries      []Song `json:"entry"` // only after a claim
}

// PlaybackMoved is the last playback that was taken from this device.
type PlaybackMoved struct {
	Epoch      int64  `json:"epoch"`
	ToDeviceID string `json:"toDeviceId"`
}

type PlaybackSnapshot struct {
	Moved       PlaybackMoved     `json:"moved"`
	HeartbeatMs int64             `json:"heartbeatMs"`
	Sessions    []PlaybackSession `json:"sessions"`
}

type PlaybackConflict struct {
	Reason          string `json:"reason"`
	MovedToDeviceID string `json:"movedToDeviceId"`
}

// HandoffError is an error from the server itself, not from the connection.
type HandoffError struct {
	Code     int
	Message  string
	Conflict *PlaybackConflict
}

func (e *HandoffError) Error() string { return e.Message }

func (e *HandoffError) movedTo(deviceID string) bool {
	return e.Conflict != nil && e.Conflict.Reason == "moved" && e.Conflict.MovedToDeviceID == deviceID
}

const codeNoPlayback = 70

func HandoffSupported() bool {
	data, err := subsonicGET("/getOpenSubsonicExtensions", nil)
	if err != nil {
		return false
	}

	for _, extension := range data.Response.Extensions {
		if extension.Name == "playbackHandoff" && slices.Contains(extension.Versions, 1) {
			return true
		}
	}

	return false
}

type Device struct {
	ID   string
	Name string
}

var deviceIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// LoadDevice reads the device ID, or creates it on the first run. It is kept
// out of the config directory because users copy that between machines.
func LoadDevice() Device {
	name, _ := os.Hostname()
	device := Device{Name: name[:min(len(name), 64)]}

	stateDir := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(stateDir) {
		home, _ := os.UserHomeDir()
		stateDir = filepath.Join(home, ".local", "state")
	}
	path := filepath.Join(stateDir, "subtui", "device_id")

	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); deviceIDPattern.MatchString(id) {
			device.ID = id
			return device
		}
	}

	device.ID = newUUID()
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(device.ID+"\n"), 0o600)
	}
	if err != nil {
		log.Printf("[Handoff] Could not store the device ID: %v", err)
	}

	return device
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails since Go 1.24
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (d Device) params() url.Values {
	return url.Values{
		"deviceId":   {d.ID},
		"deviceName": {d.Name},
		"deviceType": {"desktop"},
	}
}

func handoffPOST(endpoint string, params url.Values) (*SubsonicResponse, error) {
	data, err := subsonicPOST(endpoint, params)
	if err != nil {
		return nil, err
	}

	return data, data.handoffError()
}

func (r *SubsonicResponse) handoffError() error {
	if r.Response.Status == "ok" {
		return nil
	}

	e := &HandoffError{Message: "unknown server error", Conflict: r.Response.PlaybackConflict}
	if r.Response.Error != nil {
		e.Code, e.Message = r.Response.Error.Code, r.Response.Error.Message
	}
	return e
}

// SaveQueue stores the queue of this device. Epoch 0 starts a new playback, and
// a negative position lets the server decide. An empty queue ends the playback
// and returns no session.
func (d Device) SaveQueue(epoch int64, ids []string, index int, positionMs int64) (*PlaybackSession, error) {
	params := d.params()
	if epoch != 0 {
		params.Set("epoch", strconv.FormatInt(epoch, 10))
	}
	if len(ids) > 0 {
		params["id"] = ids
		params.Set("currentIndex", strconv.Itoa(index))
		if positionMs >= 0 {
			params.Set("position", strconv.FormatInt(positionMs, 10))
		}
	}

	data, err := handoffPOST("/savePlayQueueByIndex", params)
	if err != nil {
		return nil, err
	}

	return data.Response.PlaybackSession, nil
}

func (d Device) Report(epoch int64, songID string, state string, positionMs int64) error {
	params := d.params()
	params.Set("epoch", strconv.FormatInt(epoch, 10))
	params.Set("mediaId", songID)
	params.Set("mediaType", "song")
	params.Set("positionMs", strconv.FormatInt(max(positionMs, 0), 10))
	params.Set("state", state)
	params.Set("ignoreScrobble", "true") // SubTUI scrobbles itself

	_, err := handoffPOST("/reportPlayback", params)
	return err
}

func (d Device) Sessions() (*PlaybackSnapshot, error) {
	data, err := handoffPOST("/getPlaybackSessions", d.params())
	if err != nil {
		return nil, err
	}

	return &data.Response.PlaybackSessions, nil
}

// Claim moves the playback of another device to this one. It fails with a
// conflict if that device no longer has the playback with fromEpoch.
func (d Device) Claim(fromDeviceID string, fromEpoch int64) (*PlaybackSession, error) {
	session, err := d.claim(fromDeviceID, fromEpoch)

	var answer *HandoffError
	if err == nil || errors.As(err, &answer) {
		return session, err
	}

	// The response was lost, so the playback may already be here.
	session, err = d.claim(fromDeviceID, fromEpoch)
	if errors.As(err, &answer) && (answer.Code == codeNoPlayback || answer.movedTo(d.ID)) {
		return d.claim(d.ID, 0)
	}
	return session, err
}

func (d Device) claim(fromDeviceID string, fromEpoch int64) (*PlaybackSession, error) {
	params := d.params()
	params.Set("fromDeviceId", fromDeviceID)
	if fromEpoch != 0 {
		params.Set("fromEpoch", strconv.FormatInt(fromEpoch, 10))
	}

	data, err := handoffPOST("/claimPlayback", params)
	if err != nil {
		return nil, err
	}

	s := data.Response.PlaybackSession
	if s == nil || s.Epoch == 0 || s.CurrentIndex < 0 || s.CurrentIndex >= len(s.Entries) {
		return nil, &HandoffError{Message: "server returned an invalid playback"}
	}
	return s, nil
}

// Events calls handle for each event until the stream ends or goes silent.
func (d Device) Events(ctx context.Context, handle func(PlaybackSnapshot)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(eventSilence, cancel)
	defer watchdog.Stop()

	resp, err := postForm(ctx, eventClient, "/playbackEvents", d.params())
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "text/event-stream" {
		data, err := decodeResponse(resp, "/playbackEvents")
		if err == nil {
			err = data.handoffError()
		}
		if err == nil {
			err = errors.New("server did not return an event stream")
		}
		return err
	}

	var event, data string
	lines := bufio.NewReader(resp.Body)
	for {
		line, err := lines.ReadString('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		watchdog.Reset(eventSilence)

		line = strings.TrimRight(line, "\r\n")
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case field == "event":
			event = value
		case field == "data":
			data += value + "\n"
		case line == "":
			if event == "sessions" {
				var snapshot PlaybackSnapshot
				if err := json.Unmarshal([]byte(data), &snapshot); err != nil {
					return err
				}
				handle(snapshot)
			}
			event, data = "", ""
		}
	}
}

func SubsonicGetSong(id string) (*Song, error) {
	data, err := subsonicGET("/getSong", url.Values{"id": {id}})
	if err != nil {
		return nil, err
	}
	if data.Response.Song == nil {
		return nil, fmt.Errorf("song not found")
	}

	return data.Response.Song, nil
}
