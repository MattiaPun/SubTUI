package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
	"github.com/MattiaPun/SubTUI/v2/internal/player"
	tea "github.com/charmbracelet/bubbletea"
)

// fakeServer records requests. Each new playback gets the next epoch.
type fakeServer struct {
	mu       sync.Mutex
	epoch    int
	conflict string // reason for rejecting writes that have an epoch, and claims
	down     bool
	calls    []call
}

var currentFake atomic.Pointer[fakeServer]

// TestMain starts one server for all tests, because requests in the background
// can read the server configuration at any time.
func TestMain(m *testing.M) {
	currentFake.Store(&fakeServer{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		currentFake.Load().ServeHTTP(w, r)
	}))
	api.AppServerConfig.Server.URL = server.URL
	os.Exit(m.Run())
}

type call struct {
	endpoint string
	form     url.Values
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	c := call{path.Base(r.URL.Path), r.Form}
	f.calls = append(f.calls, c)

	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}

	body := `"status":"ok"`
	switch {
	case f.conflict != "" && (c.form.Has("epoch") || c.form.Has("fromEpoch")):
		body = fmt.Sprintf(`"status":"failed","error":{"code":0,"message":"rejected"},
			"playbackConflict":{"reason":%q,"movedToDeviceId":"phone"}`, f.conflict)
		f.conflict = ""
	case c.endpoint == "claimPlayback":
		f.epoch++
		body += fmt.Sprintf(`,"playbackSession":{"epoch":%d,"state":"starting","currentIndex":1,"positionMs":60000,
			"entry":[{"id":"a","duration":100},{"id":"b","duration":100}]}`, f.epoch)
	case c.endpoint == "savePlayQueueByIndex" && !c.form.Has("epoch"):
		f.epoch++
		fallthrough
	case c.endpoint == "savePlayQueueByIndex":
		body += fmt.Sprintf(`,"playbackSession":{"epoch":%d}`, f.epoch)
	}
	_, _ = fmt.Fprintf(w, `{"subsonic-response":{%s}}`, body)
}

func (f *fakeServer) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fakeServer) find(endpoint string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []url.Values
	for _, c := range f.calls {
		if c.endpoint == endpoint {
			found = append(found, c.form)
		}
	}
	return found
}

// handoffModel returns a model that is connected to a fake server. The event
// stream is not started, so tests send events themselves.
func handoffModel(t *testing.T) (model, *fakeServer) {
	t.Helper()
	f := &fakeServer{epoch: 100}
	currentFake.Store(f)
	// Let scrobbles, which use their own goroutines, reach their own test.
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })

	h := &handoff{device: api.Device{ID: "me"}, writes: make(chan handoffWrite, 256), msgs: make(chan tea.Msg, 16)}
	h.ctx, h.cancel = t.Context(), func() {}
	go h.runWriter()

	m := InitialModel(false)
	m.handoff = h
	m.heartbeat = defaultHeartbeat
	m.focus = focusMain
	return m, f
}

// settle waits for the writer and feeds its messages to the model.
func settle(t *testing.T, m model) model {
	t.Helper()
	done := make(chan struct{})
	m.handoff.writes <- handoffWrite{gen: -1, done: done}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the writer is stuck")
	}
	for len(m.handoff.msgs) > 0 {
		m = update(m, handoffMsg{<-m.handoff.msgs})
	}
	return m
}

func update(m model, msg tea.Msg) model {
	next, _ := m.Update(msg)
	return next.(model)
}

// load answers the pending load as the player would.
func load(m model, path string) model {
	m = update(m, handoffLoadedMsg{seq: m.loadSeq, gen: m.gen, path: path})
	return update(m, statusMsg(player.PlayerStatus{Path: path, Duration: 100}))
}

func playing(t *testing.T, ids ...string) (model, *fakeServer) {
	m, f := handoffModel(t)
	for _, id := range ids {
		m.songs = append(m.songs, api.Song{ID: id})
	}
	m.setQueue(0)
	return settle(t, load(m, "p0")), f
}

func TestWithoutExtensionUsesOldQueueRequest(t *testing.T) {
	m, f := handoffModel(t)
	m.handoff = nil
	m.queue = []api.Song{{ID: "a"}, {ID: "b"}}
	m.queueIndex = 1

	m.savePlayQueue()()

	saves := f.find("savePlayQueue")
	if len(saves) != 1 || saves[0].Get("current") != "b" || saves[0].Has("deviceId") {
		t.Fatalf("savePlayQueue requests = %v", saves)
	}
	m.saveHandoffQueue(0)
	m.saveQueueEdit()
	m.reportPlayer()
	if m, _ := openDevices(m); m.(model).showDevices {
		t.Error("the device list opened")
	}
	if len(f.calls) != 1 {
		t.Errorf("requests = %v", f.calls)
	}
}

func TestLaunchDoesNotWrite(t *testing.T) {
	m, f := handoffModel(t)

	m = update(m, playQueueResultMsg{&api.PlayQueue{Current: "b", Entries: []api.Song{{ID: "a"}, {ID: "b"}}}})
	m = update(m, handoffLoadedMsg{seq: m.loadSeq, path: "p"})
	m = update(m, statusMsg(player.PlayerStatus{Path: "p", Paused: true, Current: 42}))
	m = settle(t, m)
	time.Sleep(50 * time.Millisecond) // scrobbles use their own goroutine
	f.mu.Lock()
	calls := slices.Clone(f.calls)
	f.mu.Unlock()
	for _, c := range calls {
		if c.endpoint != "getLyricsBySongId" && c.endpoint != "getCoverArt" {
			t.Errorf("unexpected request %s", c.endpoint)
		}
	}

	m = settle(t, mediaTogglePlay(m, nil))
	saves := f.find("savePlayQueueByIndex")
	if len(saves) != 1 || saves[0].Has("epoch") || saves[0].Get("position") != "42000" || saves[0].Get("currentIndex") != "1" {
		t.Errorf("play sent %v", saves)
	}
	if m.epoch != 101 {
		t.Errorf("epoch = %d", m.epoch)
	}
}

func TestMovedEvent(t *testing.T) {
	m, f := playing(t, "a", "b")

	event := api.PlaybackSnapshot{
		Moved:    api.PlaybackMoved{Epoch: 100, ToDeviceID: "phone"},
		Sessions: []api.PlaybackSession{{DeviceID: "phone", DeviceName: "Phone"}},
	}
	m = update(m, handoffMsg{handoffEventMsg(event)})
	if m.gen == 0 || m.handoffNotice() != "" {
		t.Fatal("an old epoch stopped the playback")
	}

	event.Moved.Epoch = 101
	m = update(m, handoffMsg{handoffEventMsg(event)})
	if m.gen != 0 || m.handoffNotice() != "Playing on Phone" {
		t.Fatalf("gen = %d, notice = %q", m.gen, m.handoffNotice())
	}

	// The pause itself is not reported, and play starts a new playback.
	reports := len(f.find("reportPlayback"))
	m = settle(t, update(m, statusMsg(player.PlayerStatus{Path: "p0", Paused: true, Current: 5})))
	if len(f.find("reportPlayback")) != reports {
		t.Error("the lost playback was reported")
	}
	m = settle(t, mediaTogglePlay(m, nil))
	saves := f.find("savePlayQueueByIndex")
	if last := saves[len(saves)-1]; last.Has("epoch") || last.Get("position") != "5000" {
		t.Errorf("play sent %v", last)
	}
	if m.epoch != 102 || m.handoffNotice() != "" {
		t.Errorf("epoch = %d, notice = %q", m.epoch, m.handoffNotice())
	}
}

func TestMovedBeforeEpochIsKnown(t *testing.T) {
	m, _ := handoffModel(t)
	m.songs = []api.Song{{ID: "a"}}
	m.setQueue(0)
	m = update(m, handoffMsg{handoffEventMsg{Moved: api.PlaybackMoved{Epoch: 101, ToDeviceID: "phone"}}})
	if m = settle(t, m); m.gen != 0 {
		t.Error("the playback was not lost")
	}
}

func TestConflicts(t *testing.T) {
	for _, reason := range []string{"moved", "unknown", "superseded"} {
		m, f := playing(t, "a")
		f.set(func() { f.conflict = reason })
		gen := m.gen
		m = settle(t, update(m, statusMsg(player.PlayerStatus{Path: "p0", Duration: 100, Current: 30})))
		m = settle(t, m)

		saves := f.find("savePlayQueueByIndex")
		switch reason {
		case "moved":
			if m.gen != 0 || m.movedTo != "phone" {
				t.Errorf("moved: gen = %d, movedTo = %q", m.gen, m.movedTo)
			}
		case "unknown":
			last := saves[len(saves)-1]
			if m.gen == 0 || m.epoch != 102 || last.Has("epoch") || last.Get("position") != "30000" || m.movedTo != "" {
				t.Errorf("unknown: epoch = %d, request = %v", m.epoch, last)
			}
		case "superseded":
			if m.gen != gen || len(saves) != 1 {
				t.Errorf("superseded: gen = %d, requests = %v", m.gen, saves)
			}
		}
	}
}

func TestDuplicateSongsReportIndex(t *testing.T) {
	m, f := playing(t, "a", "a", "b")

	// mpv advances to the second "a" on its own.
	m = settle(t, update(m, statusMsg(player.PlayerStatus{Path: "p1", Duration: 100})))
	saves := f.find("savePlayQueueByIndex")
	if len(saves) != 2 || saves[1].Get("currentIndex") != "1" || saves[1].Get("epoch") != "101" || saves[1].Get("position") != "0" {
		t.Fatalf("requests after the song change = %v", saves)
	}

	m.playNext()
	m = settle(t, load(m, "p2"))
	saves = f.find("savePlayQueueByIndex")
	if len(saves) != 3 || saves[2].Get("currentIndex") != "2" {
		t.Errorf("requests after next = %v", saves)
	}

	m.viewMode = viewQueue
	m.cursorMain = 0
	settle(t, mediaDeleteSongFromQueue(m))
	saves = f.find("savePlayQueueByIndex")
	last := saves[len(saves)-1]
	if len(saves) != 4 || last.Get("currentIndex") != "1" || last.Has("position") || !slices.Equal(last["id"], []string{"a", "b"}) {
		t.Errorf("request after an edit = %v", last)
	}
}

func TestReports(t *testing.T) {
	m, f := playing(t, "a")
	status := func(current float64, paused bool) int {
		m = settle(t, update(m, statusMsg(player.PlayerStatus{Path: "p0", Duration: 1000, Current: current, Paused: paused})))
		return len(f.find("reportPlayback"))
	}

	if n := status(0.1, false); n != 1 {
		t.Errorf("steady playback: %d reports, want 1", n)
	}
	if n := status(50, false); n != 2 {
		t.Errorf("seek: %d reports, want 2", n)
	}
	if n := status(50, true); n != 3 {
		t.Errorf("pause: %d reports, want 3", n)
	}
	m.reportAt = time.Now().Add(-time.Minute)
	if n := status(50, true); n != 3 {
		t.Errorf("heartbeat while paused: %d reports, want 3", n)
	}
	if n := status(50, false); n != 4 {
		t.Errorf("resume: %d reports, want 4", n)
	}
	m.reportAt, m.reportPos = time.Now().Add(-m.heartbeat), 40
	if n := status(50, false); n != 5 {
		t.Errorf("heartbeat: %d reports, want 5", n)
	}
	if last := f.find("reportPlayback")[4]; last.Get("ignoreScrobble") != "true" || last.Get("epoch") != "101" {
		t.Errorf("report = %v", last)
	}

	ShutdownHandoff(m)
	if last := f.find("reportPlayback")[5]; last.Get("state") != "stopped" || last.Get("mediaId") != "a" {
		t.Errorf("last report = %v", last)
	}
}

// A queue that could not be saved is sent again with the same epoch, so that a
// move during the outage is noticed.
func TestFailedSaveIsRepeated(t *testing.T) {
	m, f := playing(t, "a", "b")
	f.set(func() { f.down = true })
	m.playNext()
	m = settle(t, load(m, "p1"))

	f.set(func() { f.down = false })
	m.reportAt = time.Now().Add(-time.Minute)
	settle(t, update(m, statusMsg(player.PlayerStatus{Path: "p1", Duration: 100, Current: 9})))

	saves, reports := f.find("savePlayQueueByIndex"), f.find("reportPlayback")
	if last := saves[len(saves)-1]; last.Get("epoch") != "101" || last.Get("currentIndex") != "1" {
		t.Errorf("last queue = %v", last)
	}
	if last := reports[len(reports)-1]; last.Get("mediaId") != "b" || last.Get("positionMs") != "9000" {
		t.Errorf("last report = %v", last)
	}
}

func TestClaim(t *testing.T) {
	m, f := playing(t, "x")
	saves := len(f.find("savePlayQueueByIndex"))
	m.showDevices = true
	m.devices = []handoffDevice{{session: api.PlaybackSession{DeviceID: "phone", Epoch: 7}}}

	api.AppConfig.Keybinds.Navigation.Select = []string{"enter"}
	next, _ := devicesMenu("enter", m)
	m = next.(model)
	// The model does not know the result yet and still edits the old queue.
	m.saveQueueEdit()
	m = settle(t, m)

	if len(m.queue) != 2 || m.queueIndex != 1 || m.epoch != 102 || m.showDevices {
		t.Fatalf("queue = %v, index = %d, epoch = %d", m.queue, m.queueIndex, m.epoch)
	}

	if claim := f.find("claimPlayback")[0]; claim.Get("fromDeviceId") != "phone" || claim.Get("fromEpoch") != "7" {
		t.Errorf("claim = %v", claim)
	}

	m = load(m, "p1")
	if !m.scrobbled {
		t.Error("the play would be submitted twice")
	}
	m = update(m, statusMsg(player.PlayerStatus{Path: "p1", Duration: 100, Current: 61}))
	settle(t, m)
	time.Sleep(50 * time.Millisecond)
	for _, s := range f.find("scrobble") {
		if s.Get("submission") == "true" {
			t.Errorf("submitted %v", s)
		}
	}
	if n := len(f.find("savePlayQueueByIndex")); n != saves {
		t.Errorf("the claim caused %d queue writes", n-saves)
	}
	reports := f.find("reportPlayback")
	if last := reports[len(reports)-1]; last.Get("epoch") != "102" || last.Get("mediaId") != "b" {
		t.Errorf("last report = %v", last)
	}
}

func TestFailedClaimChangesNothing(t *testing.T) {
	m, _ := playing(t, "x")
	gen := m.gen
	m = update(m, handoffMsg{handoffClaimMsg{gen: m.handoff.nextGen(), err: &api.HandoffError{Message: "no playback"}}})
	if m.gen != gen || len(m.queue) != 1 || !m.showDevices || !strings.Contains(devicesContent(m), "no playback") {
		t.Errorf("gen = %d, queue = %v, overlay = %q", m.gen, m.queue, devicesContent(m))
	}
}

func TestClaimConflictKeepsOwnPlayback(t *testing.T) {
	m, f := playing(t, "x")
	m.width = 100
	gen := m.gen
	f.set(func() { f.conflict = "moved" })
	m.showDevices = true
	m.devices = []handoffDevice{{session: api.PlaybackSession{DeviceID: "phone", Epoch: 7}}}

	api.AppConfig.Keybinds.Navigation.Select = []string{"enter"}
	next, _ := devicesMenu("enter", m)
	m = next.(model)
	reload := m.applyClaim((<-m.handoff.msgs).(handoffClaimMsg))
	if reload == nil {
		t.Fatal("the device list is not reloaded")
	}
	m = update(m, reload())

	if len(f.find("getPlaybackSessions")) != 1 || len(f.find("claimPlayback")) != 1 {
		t.Errorf("requests = %v", f.calls)
	}
	if !m.showDevices || m.devicesLoading || m.claiming || !strings.Contains(devicesContent(m), "pick again") {
		t.Errorf("overlay = %q", devicesContent(m))
	}
	if m.gen != gen || m.epoch != 101 || len(m.queue) != 1 || m.movedTo != "" {
		t.Errorf("gen = %d, epoch = %d, queue = %v, movedTo = %q", m.gen, m.epoch, m.queue, m.movedTo)
	}

	m.saveQueueEdit()
	settle(t, m)
	saves := f.find("savePlayQueueByIndex")
	if last := saves[len(saves)-1]; last.Get("epoch") != "101" {
		t.Errorf("queue after the conflict = %v", last)
	}
}
