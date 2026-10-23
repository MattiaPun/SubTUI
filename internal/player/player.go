package player

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MattiaPun/SubTUI/v2/internal/api"
	"github.com/gdrens/mpv"
)

var (
	mpvClient *mpv.Client
	mpvCmd    *exec.Cmd
)

type PlayerStatus struct {
	Title      string
	Artist     string
	Album      string
	Current    float64
	Duration   float64
	Paused     bool
	Volume     float64
	Path       string
	Codec      string // Audio codec of the decoded stream, as reported by mpv (e.g. "flac").
	Bitrate    int    // Bits per second, 0 when mpv does not know it yet.
	SampleRate int    // Hz, 0 when unknown.
	Channels   int    // Channel count, 0 when unknown.
}

// AudioInfo describes the audio stream of the loaded track. Unlike the bitrate
// it does not depend on how far playback progressed, so it can be shown as soon
// as the file is decoded.
type AudioInfo struct {
	Codec      string
	SampleRate int
	Channels   int
}

// AudioInfo returns the stream details carried by the status.
func (s PlayerStatus) AudioInfo() AudioInfo {
	return AudioInfo{
		Codec:      s.Codec,
		SampleRate: s.SampleRate,
		Channels:   s.Channels,
	}
}

// Complete reports whether every stream detail is known. mpv fills these in
// once it has decoded the first frames.
func (a AudioInfo) Complete() bool {
	return a.Codec != "" && a.Codec != "<nil>" && a.SampleRate > 0
}

const (
	volumeStep          = 5
	mpvSocketTimeout    = 5 * time.Second
	mpvSocketPollDelay  = 100 * time.Millisecond
	mpvDialProbeTimeout = 200 * time.Millisecond
)

// AcquireInstanceLock attempts to acquire an exclusive per-user lockfile so only
// one SubTUI instance owns mpv and media integrations. If another instance already
// holds the lock, it returns a no-op release function and isPrimary=false.
func AcquireInstanceLock() (release func(), isPrimary bool) {
	lockPath := filepath.Join(os.TempDir(), fmt.Sprintf("subtui_%d.lock", os.Getuid()))
	return acquireInstanceLock(lockPath)
}

func acquireInstanceLock(lockPath string) (release func(), isPrimary bool) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		// Fail open so permission issues on TempDir don't block playback.
		return func() {}, true
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return func() {}, false
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

func waitForMpvSocket(socketPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error

	for {
		conn, err := net.DialTimeout("unix", socketPath, mpvDialProbeTimeout)
		if err == nil {
			_ = conn.Close()
			return nil
		}

		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for mpv IPC socket %s: %w", socketPath, lastErr)
		}

		time.Sleep(mpvSocketPollDelay)
	}
}

func stopMpvProcess() {
	if mpvCmd == nil || mpvCmd.Process == nil {
		return
	}

	_ = mpvCmd.Process.Signal(syscall.SIGTERM)

	done := make(chan struct{})
	go func() {
		_ = mpvCmd.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = mpvCmd.Process.Kill()
		<-done
	}
}

func InitPlayer() error {
	socketPath := filepath.Join(os.TempDir(), fmt.Sprintf("subtui_mpv_socket_%d", os.Getuid()))
	log.Printf("[Player] Initializing MPV IPC at %s", socketPath)

	// Clean up stale socket if one exists from a previous crash.
	_ = os.Remove(socketPath)

	killArg := fmt.Sprintf("--input-ipc-server=%s", socketPath)
	_ = exec.Command("pkill", "-f", "--", killArg).Run()

	replayGain := strings.ToLower(api.AppConfig.App.ReplayGain)
	if replayGain != "track" && replayGain != "album" {
		replayGain = "no"
	}

	gaplessPlayback := strings.ToLower(api.AppConfig.App.GaplessPlayBack)
	if gaplessPlayback != "no" && gaplessPlayback != "weak" {
		gaplessPlayback = "yes"
	}

	args := []string{
		"--idle",
		"--no-video",
		"--input-ipc-server=" + socketPath,
		"--gapless-audio=" + gaplessPlayback,
		"--prefetch-playlist=yes",
		"--replaygain=" + replayGain,
		"--loop-file=no",
	}

	mpvCmd = exec.Command("mpv", args...)
	if err := mpvCmd.Start(); err != nil {
		return fmt.Errorf("failed to start mpv: %v", err)
	}

	if err := waitForMpvSocket(socketPath, mpvSocketTimeout); err != nil {
		stopMpvProcess()
		return err
	}

	ipcc := mpv.NewIPCClient(socketPath)
	client := mpv.NewClient(ipcc)
	mpvClient = client

	log.Printf("[Player] MPV started successfully")
	return nil
}

func ShutdownPlayer() {
	stopMpvProcess()
	mpvClient = nil
	mpvCmd = nil
}

func PlaySong(songID string, startPaused bool) error {
	log.Printf("[Player] PlaySong called for ID: %s (Paused: %v)", songID, startPaused)

	if mpvClient == nil {
		return fmt.Errorf("player not initialized")
	}

	url := api.SubsonicStream(songID) + fmt.Sprintf("&_nonce=%d", time.Now().UnixNano())
	if err := mpvClient.LoadFile(url, mpv.LoadFileModeReplace); err != nil {
		return err
	}

	_ = mpvClient.SetProperty("pause", startPaused)

	return nil
}

func EnqueueSong(songID string) error {
	if mpvClient == nil {
		return fmt.Errorf("player not initialized")
	}

	url := api.SubsonicStream(songID) + fmt.Sprintf("&_nonce=%d", time.Now().UnixNano())
	return mpvClient.LoadFile(url, mpv.LoadFileModeAppend)
}

func UpdateNextSong(songID string) {
	if mpvClient == nil {
		return
	}

	_ = mpvClient.PlayClear()

	if songID != "" {
		_ = EnqueueSong(songID)
	}
}

func SetPause(paused bool) {
	if mpvClient == nil {
		return
	}
	_ = mpvClient.SetProperty("pause", paused)
}

func TogglePause() {
	if mpvClient == nil {
		return
	}

	status := mpvClient.IsPause()
	_ = mpvClient.SetProperty("pause", !status)
}

func Stop() {
	if mpvClient == nil {
		return
	}

	_ = mpvClient.Stop()
}

func RestartSong() {
	if mpvClient == nil {
		return
	}

	_ = mpvClient.Seek(-int(mpvClient.Position()))
}

func Back10Seconds() {
	if mpvClient == nil {
		return
	}

	_ = mpvClient.Seek(-10)
}

func Forward10Seconds() {
	if mpvClient == nil {
		return
	}

	_ = mpvClient.Seek(+10)
}

func SeekTo(seconds float64) {
	if mpvClient == nil {
		return
	}
	_ = mpvClient.SetProperty("time-pos", seconds)
}

func VolumeUp() {
	if mpvClient == nil {
		return
	}

	newVolume := ((mpvClient.CurrentVolume() / volumeStep) + 1) * volumeStep
	SetVolume(newVolume)
}

func VolumeDown() {
	if mpvClient == nil {
		return
	}

	newVolume := ((mpvClient.CurrentVolume() - 1) / volumeStep) * volumeStep
	SetVolume(newVolume)
}

func GetVolume() float64 {
	if mpvClient == nil {
		return 0
	}

	vol, _ := mpvClient.GetFloatProperty("volume")
	return vol
}

func SetVolume(volume int) {
	if mpvClient == nil {
		return
	}

	if volume < 0 {
		volume = 0
	} else if volume > 100 {
		volume = 100
	}
	_ = mpvClient.Volume(volume)
}

func GetPlayerStatus() PlayerStatus {
	if mpvClient == nil {
		return PlayerStatus{}
	}

	title := mpvClient.GetProperty("media-title")
	artist := mpvClient.GetProperty("metadata/by-key/artist")
	album := mpvClient.GetProperty("metadata/by-key/album")

	pos := mpvClient.Position()
	dur := mpvClient.Duration()
	paused := mpvClient.IsPause()
	vol, _ := mpvClient.GetFloatProperty("volume")

	path := mpvClient.GetProperty("path")

	// Audio stream details. These describe what mpv is actually decoding,
	// which can differ from the file stored on the server.
	codec := mpvClient.GetProperty("audio-codec-name")
	if codec == "<nil>" {
		codec = ""
	}
	bitrate, _ := mpvClient.GetFloatProperty("audio-bitrate")
	sampleRate, _ := mpvClient.GetFloatProperty("audio-params/samplerate")
	channels, _ := mpvClient.GetFloatProperty("audio-params/channel-count")

	return PlayerStatus{
		Title:      fmt.Sprintf("%v", title),
		Artist:     fmt.Sprintf("%v", artist),
		Album:      fmt.Sprintf("%v", album),
		Current:    pos,
		Duration:   dur,
		Paused:     paused,
		Volume:     vol,
		Path:       fmt.Sprintf("%v", path),
		Codec:      codec,
		Bitrate:    int(bitrate),
		SampleRate: int(sampleRate),
		Channels:   int(channels),
	}
}
