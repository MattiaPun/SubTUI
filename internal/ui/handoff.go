package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
	"github.com/MattiaPun/SubTUI/v2/internal/player"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	defaultHeartbeat = 10 * time.Second
	shutdownTimeout  = 2 * time.Second
	maxReconnect     = 30 * time.Second

	// keepPosition lets the server keep the position of the current track.
	keepPosition = -1
)

// handoff talks to a server with the playbackHandoff extension.
//
// Playbacks get a local generation number, because their epoch is only known
// once the server has answered. Generation 0 is a queue that the server does not
// know about, for example after launch.
type handoff struct {
	device api.Device
	writes chan handoffWrite
	msgs   chan tea.Msg
	ctx    context.Context
	cancel context.CancelFunc

	lastGen int64        // used by the model only
	minGen  atomic.Int64 // older writes are dropped
}

// handoffWrite is a queue, a report (state is set) or a claim (claimFrom is set).
type handoffWrite struct {
	gen        int64
	ids        []string
	index      int
	positionMs int64

	songID string
	state  string

	claimFrom  string
	claimEpoch int64

	done chan struct{} // closed when the write was handled
}

type handoffState struct {
	handoff *handoff // nil without the extension and in read-only mode

	gen       int64
	epoch     int64 // 0 until the server has answered
	lastMoved api.PlaybackMoved
	movedTo   string // device that took the playback
	sessions  []api.PlaybackSession
	heartbeat time.Duration

	// The last report. An empty state means that a report is due.
	reportSong  string
	reportState string
	reportPos   float64
	reportAt    time.Time

	// A status that was sampled while a song loads can still describe the
	// previous one, so it is ignored until loadDone reaches loadSeq.
	loadSeq        int
	loadDone       int
	loadedPath     string
	loadedScrobble bool

	// "Listen here" overlay
	showDevices    bool
	devicesLoading bool
	devices        []handoffDevice
	devicesErr     string
	claiming       bool
}

type handoffDevice struct {
	session api.PlaybackSession
	title   string
}

type handoffMsg struct{ msg tea.Msg }

type handoffEventMsg api.PlaybackSnapshot

type handoffEpochMsg struct {
	gen   int64
	epoch int64
}

type handoffConflictMsg struct {
	epoch    int64
	conflict api.PlaybackConflict
}

type handoffReportFailedMsg struct{ gen int64 }

type handoffClaimMsg struct {
	gen     int64
	session *api.PlaybackSession
	err     error
}

type handoffLoadedMsg struct {
	seq    int
	gen    int64
	path   string
	resume bool
	err    error
}

type handoffDevicesMsg struct {
	snapshot *api.PlaybackSnapshot
	devices  []handoffDevice
	err      error
}

func startHandoff(device api.Device) *handoff {
	h := &handoff{
		device: device,
		// Dropping a write when this is full is fine, the next queue write
		// contains the full queue again.
		writes: make(chan handoffWrite, 256),
		msgs:   make(chan tea.Msg, 16),
	}
	h.ctx, h.cancel = context.WithCancel(context.Background())

	go h.runWriter()
	go h.runEvents()

	return h
}

func (h *handoff) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-h.msgs:
			return handoffMsg{msg}
		case <-h.ctx.Done():
			return nil
		}
	}
}

func (h *handoff) send(msg tea.Msg) {
	select {
	case h.msgs <- msg:
	case <-h.ctx.Done():
	}
}

func (h *handoff) write(w handoffWrite) bool {
	select {
	case h.writes <- w:
		return true
	default:
		log.Printf("[Handoff] Too many waiting requests, dropped one")
		return false
	}
}

func (h *handoff) nextGen() int64 {
	h.lastGen++
	return h.lastGen
}

type handoffWriter struct {
	*handoff
	gen    int64 // playback that epoch belongs to
	epoch  int64
	failed *handoffWrite // queue that did not reach the server
}

// runWriter sends all writes from one goroutine to keep them in order.
func (h *handoff) runWriter() {
	w := handoffWriter{handoff: h}
	for next := range h.writes {
		if next.gen >= h.minGen.Load() {
			w.handle(next)
		}
		if next.done != nil {
			close(next.done)
		}
	}
}

func (w *handoffWriter) handle(next handoffWrite) {
	// Queued for the old playback while a claim was running.
	if next.gen < w.gen {
		return
	}

	switch {
	case next.claimFrom != "":
		session, err := w.device.Claim(next.claimFrom, next.claimEpoch)
		if err == nil {
			w.gen, w.epoch, w.failed = next.gen, session.Epoch, nil
		}
		w.send(handoffClaimMsg{gen: next.gen, session: session, err: err})

	case next.state == "":
		w.saveQueue(next)

	default:
		// The server has to know the queue before it accepts a report.
		if w.failed != nil && w.failed.gen == next.gen {
			w.saveQueue(*w.failed)
		}
		if w.failed != nil || w.gen != next.gen {
			w.send(handoffReportFailedMsg{gen: next.gen})
			return
		}

		err := w.device.Report(w.epoch, next.songID, next.state, next.positionMs)
		if err != nil && !w.conflict(err) {
			log.Printf("[Handoff] Report failed: %v", err)
			w.send(handoffReportFailedMsg{gen: next.gen})
		}
	}
}

func (w *handoffWriter) saveQueue(next handoffWrite) {
	epoch := w.epoch
	if w.gen != next.gen {
		epoch = 0 // a new playback
	}

	w.failed = nil
	session, err := w.device.SaveQueue(epoch, next.ids, next.index, next.positionMs)
	if err != nil {
		if !w.conflict(err) {
			log.Printf("[Handoff] Saving the queue failed: %v", err)
			w.failed = &next
		}
		return
	}

	if session != nil && epoch == 0 {
		w.gen, w.epoch = next.gen, session.Epoch
		w.send(handoffEpochMsg{gen: next.gen, epoch: session.Epoch})
	}
}

func (w *handoffWriter) conflict(err error) bool {
	var answer *api.HandoffError
	if !errors.As(err, &answer) || answer.Conflict == nil {
		return false
	}

	w.send(handoffConflictMsg{epoch: w.epoch, conflict: *answer.Conflict})
	return true
}

func (h *handoff) runEvents() {
	delay := time.Second
	for h.ctx.Err() == nil {
		err := h.device.Events(h.ctx, func(snapshot api.PlaybackSnapshot) {
			delay = time.Second
			h.send(handoffEventMsg(snapshot))
		})
		log.Printf("[Handoff] Event stream closed: %v", err)

		select {
		case <-time.After(delay):
		case <-h.ctx.Done():
		}
		delay = min(delay*2, maxReconnect)
	}
}

// ShutdownHandoff tells the server that playback stopped.
func ShutdownHandoff(final tea.Model) {
	m, ok := final.(model)
	if !ok || m.handoff == nil {
		return
	}

	m.handoff.cancel()
	if m.gen == 0 {
		return
	}

	player.SetPause(true)
	done := make(chan struct{})
	if m.handoff.write(m.stoppedReport(m.playerStatus.Current, done)) {
		select {
		case <-done:
		case <-time.After(shutdownTimeout):
		}
	}
}

func (m model) stoppedReport(position float64, done chan struct{}) handoffWrite {
	return handoffWrite{
		gen:        m.gen,
		songID:     m.reportSong,
		state:      "stopped",
		positionMs: int64(position * 1000),
		done:       done,
	}
}

// saveHandoffQueue sends the queue, as a new playback if gen is 0.
func (m *model) saveHandoffQueue(positionMs int64) {
	if m.handoff == nil {
		return
	}

	if m.gen == 0 {
		m.gen = m.handoff.nextGen()
		m.handoff.minGen.Store(m.gen)
		m.epoch = 0
		m.movedTo = ""
		m.claiming = false
		m.reportState = ""
		m.reportAt = time.Time{}
	}

	w := handoffWrite{gen: m.gen, index: m.queueIndex, positionMs: positionMs}
	for _, song := range m.queue {
		w.ids = append(w.ids, song.ID)
	}
	if len(m.queue) > 0 {
		m.reportSong = m.queue[m.queueIndex].ID
	}
	if positionMs >= 0 {
		m.reportPos = float64(positionMs) / 1000
		if m.reportState != "" {
			m.reportAt = time.Now()
		}
	}
	m.handoff.write(w)
}

func (m *model) saveQueueEdit() {
	if m.gen == 0 {
		return
	}

	m.saveHandoffQueue(keepPosition)
	if len(m.queue) == 0 {
		m.gen = 0 // the server ended the playback
	}
}

// playNewQueue plays the queue from index as a new playback.
func (m *model) playNewQueue(index int) tea.Cmd {
	if len(m.queue) > 0 {
		m.gen = 0
	}

	return m.playQueueIndex(index, false)
}

// resumeUnregistered starts a queue that the server does not know about. It
// returns false if there is nothing to register.
func (m *model) resumeUnregistered() bool {
	if m.handoff == nil || m.gen != 0 || len(m.queue) == 0 {
		return false
	}

	m.saveHandoffQueue(int64(m.playerStatus.Current * 1000))
	player.SetPause(false)
	go api.SubsonicScrobble(m.queue[m.queueIndex].ID, false)
	return true
}

// followPlayer updates the queue index after mpv switched songs. It does not
// compare song IDs, since a queue can contain a song twice.
func (m *model) followPlayer() {
	if m.playerStatus.Path == m.loadedPath {
		return // playQueueIndex or a claim loaded this song
	}

	if m.loopMode != LoopOne {
		if m.queueIndex+1 < len(m.queue) {
			m.queueIndex++
		} else if m.loopMode == LoopAll {
			m.queueIndex = 0
		}
	}

	if m.gen != 0 {
		m.saveHandoffQueue(0)
	}
}

// reportPlayer sends a report after a state change or seek, and as a heartbeat.
func (m *model) reportPlayer() {
	if m.handoff == nil || m.gen == 0 || m.queueIndex >= len(m.queue) {
		return
	}

	state := "playing"
	if m.playerStatus.Paused {
		state = "paused"
	}

	elapsed := time.Since(m.reportAt)
	due := elapsed >= m.heartbeat
	switch m.reportState {
	case "": // nothing sent yet, or the last report failed
	case state:
		expected, tolerance := m.reportPos, 0.05
		if state == "playing" {
			expected, tolerance = expected+elapsed.Seconds(), 1
		} else {
			due = false
		}
		due = due || math.Abs(m.playerStatus.Current-expected) > tolerance
	default:
		due = true
	}
	if !due {
		return
	}

	m.reportSong = m.queue[m.queueIndex].ID
	m.reportState = state
	m.reportPos = m.playerStatus.Current
	m.reportAt = time.Now()
	m.handoff.write(handoffWrite{
		gen:        m.gen,
		songID:     m.reportSong,
		state:      state,
		positionMs: int64(m.reportPos * 1000),
	})
}

func (m *model) endPlayback(position float64) {
	if m.handoff == nil || m.gen == 0 {
		return
	}

	m.handoff.write(m.stoppedReport(position, nil))
	m.gen = 0
}

func (m *model) losePlayback(toDeviceID string) {
	player.SetPause(true)
	m.handoff.minGen.Store(m.gen + 1)
	m.gen = 0
	m.epoch = 0
	m.movedTo = toDeviceID
}

// checkMoved also runs when the epoch arrives, as the event can come first.
func (m *model) checkMoved() {
	if m.gen != 0 && m.epoch != 0 && m.lastMoved.Epoch == m.epoch {
		m.losePlayback(m.lastMoved.ToDeviceID)
	}
}

func (m model) handleHandoff(msg handoffMsg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch msg := msg.msg.(type) {
	case handoffEventMsg:
		m.applySnapshot(api.PlaybackSnapshot(msg))

	case handoffEpochMsg:
		if msg.gen == m.gen {
			m.epoch = msg.epoch
			m.checkMoved()
		}

	case handoffConflictMsg:
		if m.gen == 0 || msg.epoch != m.epoch {
			break
		}
		switch msg.conflict.Reason {
		case "moved":
			m.losePlayback(msg.conflict.MovedToDeviceID)
		case "unknown":
			m.gen = 0
			if len(m.queue) > 0 {
				m.saveHandoffQueue(int64(m.playerStatus.Current * 1000))
			}
		}

	case handoffReportFailedMsg:
		if msg.gen == m.gen {
			m.reportState = "" // try again after the heartbeat interval
		}

	case handoffClaimMsg:
		cmd = m.applyClaim(msg)
	}

	return m, tea.Batch(cmd, m.handoff.wait())
}

func (m *model) applySnapshot(snapshot api.PlaybackSnapshot) {
	m.sessions = snapshot.Sessions
	m.lastMoved = snapshot.Moved
	if snapshot.HeartbeatMs > 0 {
		m.heartbeat = time.Duration(snapshot.HeartbeatMs) * time.Millisecond
	}
	m.checkMoved()
}

func (m *model) applyClaim(msg handoffClaimMsg) tea.Cmd {
	if msg.gen < m.handoff.minGen.Load() {
		return nil // the user started something else in the meantime
	}

	m.claiming = false
	if msg.err != nil {
		m.devicesErr = msg.err.Error()
		m.showDevices = true

		// This conflict is about the other device, not about our own playback.
		var answer *api.HandoffError
		if errors.As(msg.err, &answer) && answer.Conflict != nil {
			m.devicesErr = "Playback on that device changed, pick again"
			m.devicesLoading = true
			m.devices = nil
			m.cursorPopup = 0
			return getDevicesCmd(m.handoff.device)
		}
		return nil
	}

	s := msg.session
	m.showDevices = false
	m.movedTo = ""
	m.queue = s.Entries
	m.gen = msg.gen
	m.handoff.minGen.Store(m.gen)
	m.epoch = s.Epoch
	m.reportSong = s.Entries[s.CurrentIndex].ID
	m.reportState = ""
	m.reportAt = time.Time{}
	if m.viewMode == viewQueue {
		m.cursorMain = s.CurrentIndex
		m.mainOffset = max(0, m.cursorMain-2)
		*m = resetSelection(*m)
	}

	// Load paused, the playback can move again before the song is ready.
	player.SetPause(true)
	position := float64(s.PositionMs) / 1000
	cmd := m.loadQueueIndex(s.CurrentIndex, true, position, s.State == "starting" || s.State == "playing")

	// The source device has already submitted this play.
	target := 240.0
	if duration := s.Entries[s.CurrentIndex].Duration; duration > 0 {
		target = math.Min(float64(duration)/2, target)
	}
	m.loadedScrobble = position >= target

	m.checkMoved()
	return cmd
}

func (m model) handleHandoffLoaded(msg handoffLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
	}
	if msg.seq != m.loadSeq {
		return m, nil
	}

	m.loadDone = msg.seq
	m.loadedPath = msg.path
	switch {
	case msg.gen != 0 && m.gen == 0:
		// Lost while the song was loading
		player.SetPause(true)
	case msg.resume && msg.gen == m.gen:
		player.SetPause(false)
	}

	return m, nil
}

func openDevices(m model) (tea.Model, tea.Cmd) {
	if m.handoff == nil {
		return m, nil
	}

	m.showDevices = true
	m.devicesLoading = true
	m.devices = nil
	m.devicesErr = ""
	m.cursorPopup = 0

	return m, getDevicesCmd(m.handoff.device)
}

func getDevicesCmd(device api.Device) tea.Cmd {
	return func() tea.Msg {
		snapshot, err := device.Sessions()
		if err != nil {
			return handoffDevicesMsg{err: err}
		}

		var devices []handoffDevice
		for _, session := range snapshot.Sessions {
			if session.DeviceID == device.ID {
				continue
			}

			title := "Unknown song"
			if song, err := api.SubsonicGetSong(session.TrackID); err == nil {
				title = song.Title
			}
			devices = append(devices, handoffDevice{session, title})
		}

		return handoffDevicesMsg{snapshot: snapshot, devices: devices}
	}
}

func (m model) handleHandoffDevices(msg handoffDevicesMsg) (tea.Model, tea.Cmd) {
	m.devicesLoading = false
	if msg.err != nil {
		m.devicesErr = msg.err.Error()
		return m, nil
	}

	m.devices = msg.devices
	m.cursorPopup = max(0, min(m.cursorPopup, len(m.devices)-1))
	m.applySnapshot(*msg.snapshot)

	return m, nil
}

func devicesMenu(key string, m model) (tea.Model, tea.Cmd) {
	switch {
	case keyMatches(key, api.AppConfig.Keybinds.Global.Back), keyMatches(key, api.AppConfig.Keybinds.Media.ListenHere):
		m.showDevices = false

	case keyMatches(key, api.AppConfig.Keybinds.Navigation.Up):
		m.cursorPopup = max(0, m.cursorPopup-1)

	case keyMatches(key, api.AppConfig.Keybinds.Navigation.Down):
		m.cursorPopup = max(0, min(m.cursorPopup+1, len(m.devices)-1))

	case keyMatches(key, api.AppConfig.Keybinds.Navigation.Select):
		if m.claiming || m.cursorPopup >= len(m.devices) {
			break
		}

		session := m.devices[m.cursorPopup].session
		m.devicesErr = ""
		m.claiming = m.handoff.write(handoffWrite{
			gen:        m.handoff.nextGen(),
			claimFrom:  session.DeviceID,
			claimEpoch: session.Epoch,
		})
		if !m.claiming {
			m.devicesErr = "The server does not respond"
		}
	}

	return m, nil
}

func devicesContent(m model) string {
	width := max(20, m.width-14) // border, padding and some background

	var rows []string
	for i, device := range m.devices {
		s := device.session
		state := s.State
		if !s.Online {
			state += ", offline"
		}

		cursor, style := "  ", lipgloss.NewStyle()
		if m.cursorPopup == i {
			cursor, style = "> ", highlightStyle.Bold(true)
		}

		status := fmt.Sprintf("  %s (%s)", formatDuration(int(s.PositionMs/1000)), state)
		name := truncate(deviceLabel(s), width/3)
		title := truncate(device.title, width-lipgloss.Width(cursor+name+status)-2)
		rows = append(rows, cursor+style.Render(name)+"  "+title+subtleStyle.Render(status))
	}

	switch {
	case m.devicesLoading:
		rows = append(rows, "Loading...")
	case len(m.devices) == 0 && m.devicesErr == "":
		rows = append(rows, "No playback on other devices")
	}
	if m.claiming {
		rows = append(rows, "", "Moving playback...")
	}
	if m.devicesErr != "" {
		rows = append(rows, "", truncate("Error: "+api.SanitizeDisplayString(m.devicesErr), width))
	}

	return strings.Join(rows, "\n")
}

func deviceLabel(s api.PlaybackSession) string {
	if s.DeviceName == "" {
		return "Unnamed device"
	}
	return api.SanitizeDisplayString(s.DeviceName)
}

func (m model) handoffNotice() string {
	if m.movedTo == "" {
		return ""
	}

	for _, s := range m.sessions {
		if s.DeviceID == m.movedTo {
			return "Playing on " + deviceLabel(s)
		}
	}
	return "Playing on another device"
}
